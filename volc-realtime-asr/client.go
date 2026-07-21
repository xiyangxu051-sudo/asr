package main

import (
	"context"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

// Client 实时流式 ASR 客户端（明文，连 proxy）。
type Client struct {
	url  string
	user string // X-User-Id（用量归因；proxy 配置里已有 api_key/endpoint）
}

func NewClient(url, user string) *Client { return &Client{url: url, user: user} }

// Run 连接 proxy，发首包 → 边读音频源边发 → 源结束发末包；文字通过 onText 实时回流。
// 返回时识别结束（收到末包）或出错。
func (c *Client) Run(ctx context.Context, src AudioSource, onText func(text string, isLast bool)) error {
	hdr := http.Header{}
	if c.user != "" {
		hdr.Set("X-User-Id", c.user)
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, c.url, hdr)
	if err != nil {
		return err
	}
	defer conn.Close()

	// ctx 取消关连接
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	// 1) 首包
	payload := map[string]any{
		"audio":   map[string]any{"format": "wav", "codec": "raw", "rate": src.SampleRate(), "bits": 16, "channel": 1},
		"request": map[string]any{"model_name": "bigmodel"},
	}
	if err := writeMsg(conn, buildFullRequest(1, payload)); err != nil {
		return err
	}

	// 2) 发送 goroutine：实时读源 → 发音频帧 → 源结束发末包
	var (
		seq     int32 = 2
		sendErr error
		wg      sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			chunk, last, err := src.Next()
			if err != nil {
				sendErr = err
				_ = conn.Close() // 出错唤醒接收
				return
			}
			if err := writeMsg(conn, buildAudioRequest(seq, chunk, last)); err != nil {
				sendErr = err
				return
			}
			if last {
				return
			}
			seq++
		}
	}()

	// 3) 接收：实时把文字回调出去，直到末包
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			wg.Wait()
			if sendErr != nil {
				return sendErr
			}
			return err
		}
		text, isLast, _ := parseResponse(msg)
		if text != "" || isLast {
			onText(text, isLast)
		}
		if isLast {
			wg.Wait()
			return nil
		}
	}
}

func writeMsg(conn *websocket.Conn, data []byte) error {
	return conn.WriteMessage(websocket.BinaryMessage, data)
}
