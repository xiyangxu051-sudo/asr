package sauc

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// Client 是明文 SAUC WebSocket 客户端，入参/默认值/逻辑对齐 Python AsrWebSocketClient
// （不含加密——加密由链路后方的 proxy 承担）。可被多个 goroutine 复用。
type Client struct {
	opts options
}

// NewClient 创建客户端。至少需要 WithBaseURL / WithAPIKey / WithEndpoint。
// baseURL 会按 Python 规则处理：https/http→wss，并补 asr_suffix。
func NewClient(opts ...Option) (*Client, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	o.baseURL = processBaseURL(o.baseURL, o.asrSuffix)
	if err := o.validate(); err != nil {
		return nil, err
	}
	return &Client{opts: o}, nil
}

// Stream 表示一次识别会话，支持三段式：Connect → SendAudio×N → Close。
//
//	responses, _ := client.Connect(ctx)        // 1. 建连 + 首包
//	responses.SendAudio(chunk1, false)         // 2. 喂音频（任意来源，调用方控分段/节奏）
//	responses.SendAudio(chunkN, true)          //    末段（isLast=true）发末包
//	for resp := range responses.Responses() { ... }
//	responses.Close()                          // 3. 关连接
type Stream struct {
	conn         *websocket.Conn
	responses    chan *Response
	done         chan struct{}
	err          error
	seq          int32
	writeTimeout time.Duration
	mu           sync.Mutex // 保护 seq 与写连接
}

func (s *Stream) Responses() <-chan *Response { return s.responses }

// Err 阻塞直到会话结束，返回过程中的错误（无错误返回 nil）。
func (s *Stream) Err() error {
	<-s.done
	return s.err
}

// Connect 建立连接并发送首包，返回会话 Stream。之后用 SendAudio 喂音频。
func (c *Client) Connect(ctx context.Context) (*Stream, error) {
	headers := c.buildAuthHeaders()
	dialer := websocket.Dialer{HandshakeTimeout: c.opts.connectTimeout}
	conn, _, err := dialer.DialContext(ctx, c.opts.baseURL, headers)
	if err != nil {
		return nil, fmt.Errorf("websocket dial: %w", err)
	}

	s := &Stream{
		conn:         conn,
		responses:    make(chan *Response, 16),
		done:         make(chan struct{}),
		seq:          1,
		writeTimeout: c.opts.connectTimeout,
	}

	// ctx 取消时关连接，使阻塞的 Read/Write 立即返回。
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	// 1) 首包
	fullReq, err := c.buildFullClientRequest(s.seq)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := s.write(fullReq); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send full request: %w", err)
	}
	s.seq++

	// 接收泵：持续把响应投递到 Responses()，直到末包/出错。
	go s.recvLoop()
	return s, nil
}

// SendAudio 发送一段音频。isLast=true 表示最后一段（发末包，seq 取负）。
// 分段大小与节奏由调用方决定（麦克风实时产、文件按 200ms 切、网络流入等皆可）。
func (s *Stream) SendAudio(chunk []byte, isLast bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, err := buildAudioOnlyRequest(s.seq, chunk, isLast)
	if err != nil {
		return fmt.Errorf("build audio request: %w", err)
	}
	if err := s.write(req); err != nil {
		return fmt.Errorf("send audio: %w", err)
	}
	if !isLast {
		s.seq++
	}
	return nil
}

// Close 关闭连接（结束会话）。
func (s *Stream) Close() error { return s.conn.Close() }

// recvLoop 持续读取并转发响应，直到末包/出错，然后关闭 Stream。
func (s *Stream) recvLoop() {
	defer close(s.done)
	defer close(s.responses)
	defer s.conn.Close()
	for {
		_, msg, err := s.conn.ReadMessage()
		if err != nil {
			s.err = fmt.Errorf("read message: %w", err)
			return
		}
		resp, err := parseResponse(msg)
		if err != nil {
			s.err = fmt.Errorf("parse response: %w", err)
			return
		}
		s.responses <- resp
		if resp.IsTerminal() {
			return
		}
	}
}

func (s *Stream) write(data []byte) error {
	if s.writeTimeout > 0 {
		_ = s.conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	}
	return s.conn.WriteMessage(websocket.BinaryMessage, data)
}

// buildAuthHeaders 对齐 Python _build_auth_headers（is_secure=False，无加密头）。
func (c *Client) buildAuthHeaders() http.Header {
	h := http.Header{}
	h.Set("X-Api-Resource-Id", c.opts.endpoint)
	h.Set("X-Api-Request-Id", uuid.NewString())
	h.Set("X-Api-Connect-Id", uuid.NewString())
	h.Set("X-Api-Sequence", "-1")
	h.Set("X-Api-Key", c.opts.apiKey)
	h.Set("Authorization", "Bearer "+c.opts.apiKey)
	for k, v := range c.opts.extraHeaders {
		h.Set(k, v)
	}
	return h
}

// Execute 是三段式的便捷封装：读文件 → Connect → 按段喂音频（带节奏）→ 末包。返回会话。
// 老用法不变：stream, _ := client.Execute(ctx, "a.wav"); for r := range stream.Responses() {}
func (c *Client) Execute(ctx context.Context, audioPath string) (*Stream, error) {
	if audioPath == "" {
		return nil, fmt.Errorf("sauc: file path is empty")
	}
	content, err := readAudio(audioPath)
	if err != nil {
		return nil, err
	}
	info, err := parseWav(content)
	if err != nil {
		return nil, fmt.Errorf("parse wav: %w", err)
	}
	segSize := segmentSize(info, int(c.opts.segmentDuration/time.Millisecond))
	if segSize <= 0 {
		return nil, fmt.Errorf("invalid segment size %d", segSize)
	}

	sess, err := c.Connect(ctx)
	if err != nil {
		return nil, err
	}

	// 后台按段喂音频（带 segment_duration 节奏），末段发末包。
	go func() {
		segs := splitAudio(content, segSize)
		for i, seg := range segs {
			isLast := i == len(segs)-1
			if err := sess.SendAudio(seg, isLast); err != nil {
				return
			}
			if !isLast {
				time.Sleep(c.opts.segmentDuration)
			}
		}
	}()
	return sess, nil
}
