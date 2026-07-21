package sauc

import (
	"context"
	"testing"

	"github.com/gorilla/websocket"
)

// TestConnect_ThreeStage 直接验证三段式 API：Connect → SendAudio×N(末段 isLast) → 收响应。
func TestConnect_ThreeStage(t *testing.T) {
	handler := func(conn *websocket.Conn) {
		// 读首包
		if _, _, err := conn.ReadMessage(); err != nil {
			t.Errorf("read full request: %v", err)
			return
		}
		// 读音频直到末包
		audioFrames := 0
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				t.Errorf("read audio: %v", err)
				return
			}
			_, flags, seq, _ := parseRequestFrame(msg)
			audioFrames++
			if seq < 0 || flags == flagNegWithSequence {
				break
			}
		}
		if audioFrames != 5 {
			t.Errorf("audio frames=%d, want 5", audioFrames)
		}
		// 回 3 增量 + 1 末包
		for i, text := range []string{"你", "你好", "你好世界"} {
			r := buildServerResponse(int32(2+i), false, map[string]any{"result": map[string]any{"text": text}})
			if err := conn.WriteMessage(websocket.BinaryMessage, r); err != nil {
				t.Errorf("write resp: %v", err)
				return
			}
		}
		final := buildServerResponse(int32(5), true, map[string]any{"result": map[string]any{"text": "你好世界"}})
		if err := conn.WriteMessage(websocket.BinaryMessage, final); err != nil {
			t.Errorf("write final: %v", err)
		}
	}

	url := startMockServer(t, handler)
	client, err := NewClient(WithBaseURL(url), WithAPIKey("k"), WithEndpoint("e"))
	if err != nil {
		t.Fatal(err)
	}

	// 1) 建连 + 首包
	sess, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer sess.Close()

	// 2) 喂 5 段音频，末段 isLast=true（发末包）
	chunk := make([]byte, 100)
	for i := 0; i < 5; i++ {
		if err := sess.SendAudio(chunk, i == 4); err != nil {
			t.Fatalf("sendAudio #%d: %v", i, err)
		}
	}

	// 3) 收响应
	count := 0
	var last *Response
	for resp := range sess.Responses() {
		count++
		last = resp
	}
	if err := sess.Err(); err != nil {
		t.Fatalf("stream err: %v", err)
	}
	if count != 4 {
		t.Errorf("responses=%d, want 4", count)
	}
	if last == nil || !last.IsLastPackage || last.ResultText() != "你好世界" {
		t.Errorf("final wrong: %+v", last)
	}
}
