package sauc

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// parseRequestFrame 解析一条客户端请求帧（full/audio 通用布局）。
//
// 布局：header(4B) + seq(4B,大端) + size(4B,大端) + gzip(payload)
func parseRequestFrame(msg []byte) (msgType, flags byte, seq int32, payload []byte) {
	msgType = msg[1] >> 4
	flags = msg[1] & 0x0f
	seq = int32(binary.BigEndian.Uint32(msg[4:8]))
	size := binary.BigEndian.Uint32(msg[8:12])
	payload = msg[12 : 12+int(size)]
	return
}

// startMockServer 启动一个明文 SAUC mock 服务端，返回其 ws:// 地址。
// 服务端在 t.Cleanup 时自动关闭。
func startMockServer(t *testing.T, handler func(conn *websocket.Conn)) string {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		handler(conn)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// TestExecute_MockServer 端到端验证：SDK 连本地 mock，走完首包+音频流+流式响应+末包。
func TestExecute_MockServer(t *testing.T) {
	var (
		gotModel    string
		audioFrames int
	)

	handler := func(conn *websocket.Conn) {
		// 1) 读取首包（全量客户端请求），校验 payload 里的 model_name
		_, first, err := conn.ReadMessage()
		if err != nil {
			t.Errorf("read full request: %v", err)
			return
		}
		_, _, _, payload := parseRequestFrame(first)
		var req map[string]any
		if err := json.Unmarshal(gunzip(t, payload), &req); err != nil {
			t.Errorf("unmarshal full request: %v", err)
			return
		}
		if r, ok := req["request"].(map[string]any); ok {
			gotModel, _ = r["model_name"].(string)
		}

		// 2) 读音频包直到末包（seq 取负 / NEG_WITH_SEQUENCE）
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				t.Errorf("read audio frame: %v", err)
				return
			}
			_, flags, seq, _ := parseRequestFrame(msg)
			audioFrames++
			if seq < 0 || flags == flagNegWithSequence {
				break
			}
		}

		// 3) 回流式结果：3 条增量 + 1 条末包
		for i, text := range []string{"你", "你好", "你好世界"} {
			r := buildServerResponse(int32(2+i), false, map[string]any{
				"result": map[string]any{"text": text},
			})
			if err := conn.WriteMessage(websocket.BinaryMessage, r); err != nil {
				t.Errorf("write response: %v", err)
				return
			}
		}
		final := buildServerResponse(int32(5), true, map[string]any{
			"result": map[string]any{"text": "你好世界"},
		})
		if err := conn.WriteMessage(websocket.BinaryMessage, final); err != nil {
			t.Errorf("write final: %v", err)
		}
	}

	url := startMockServer(t, handler)

	// 准备 1s 合成 wav 临时文件
	wav := makeWavBytes(1000)
	tmp, err := os.CreateTemp("", "sauc-test-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.Write(wav); err != nil {
		t.Fatal(err)
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	// 使用默认 200ms 分包 → 1s wav 应切出 6 段
	client, err := NewClient(WithBaseURL(url), WithAPIKey("test-key"), WithEndpoint("test-ep"))
	if err != nil {
		t.Fatal(err)
	}

	stream, err := client.Execute(context.Background(), tmp.Name())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}

	var texts []string
	count := 0
	var last *Response
	for resp := range stream.Responses() {
		count++
		texts = append(texts, resp.ResultText())
		last = resp
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream ended with error: %v", err)
	}

	// 断言
	if gotModel != "bigmodel" {
		t.Errorf("server saw model = %q, want bigmodel", gotModel)
	}
	if audioFrames != 6 {
		t.Errorf("server received %d audio frames, want 6", audioFrames)
	}
	if count != 4 {
		t.Errorf("client received %d responses, want 4 (3 incremental + 1 final)", count)
	}
	if last == nil || !last.IsLastPackage {
		t.Errorf("last response not terminal: %+v", last)
	}
	if last != nil && last.ResultText() != "你好世界" {
		t.Errorf("final text = %q, want 你好世界", last.ResultText())
	}
	t.Logf("ok: model=%q audioFrames=%d responses=%d texts=%v", gotModel, audioFrames, count, texts)
}

// TestExecute_ContextCancel 验证 ctx 取消能中断收发并干净返回。
func TestExecute_ContextCancel(t *testing.T) {
	// 这个服务端收到首包后故意不回任何响应（也不读音频），让客户端阻塞在接收。
	handler := func(conn *websocket.Conn) {
		_, _, err := conn.ReadMessage() // 只读首包
		if err != nil {
			return
		}
		// 阻塞住不响应；连接随后被客户端取消时关闭
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}
	url := startMockServer(t, handler)

	wav := makeWavBytes(1000)
	tmp, _ := os.CreateTemp("", "sauc-test-*.wav")
	tmp.Write(wav)
	tmp.Close()
	defer os.Remove(tmp.Name())

	ctx, cancel := context.WithCancel(context.Background())
	client, _ := NewClient(WithBaseURL(url), WithAPIKey("test-key"), WithEndpoint("test-ep"))
	stream, err := client.Execute(ctx, tmp.Name())
	if err != nil {
		t.Fatal(err)
	}

	// 立刻取消
	cancel()

	consumed := 0
	for range stream.Responses() {
		consumed++
	}
	// 取消后 Err 应非 nil（读循环因连接关闭而出错）
	if err := stream.Err(); err == nil {
		t.Error("want non-nil error after cancel, got nil")
	}
	t.Logf("cancel handled: consumed=%d err=%v", consumed, stream.Err())
}
