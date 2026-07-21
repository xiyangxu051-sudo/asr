package main

import (
	"encoding/binary"
	"fmt"
	"testing"
)

// buildFinalFrame 构造一条末包 SAUC 响应（compression=0 明文 JSON），含 audio_info.duration。
func buildFinalFrame(durationMs int) []byte {
	body := fmt.Appendf(nil, `{"audio_info":{"duration":%d},"result":{"text":"x"}}`, durationMs)
	frame := []byte{
		0x11, // (V1<<4)|1, headerSize=1
		0x92, // (0x9<<4)|0x02  SERVER_FULL_RESPONSE + 末包
		0x10, // (JSON<<4)|0    serialization=JSON, compression=0
		0x00,
	}
	sz := make([]byte, 4)
	binary.BigEndian.PutUint32(sz, uint32(len(body)))
	frame = append(frame, sz...)
	frame = append(frame, body...)
	return frame
}

// TestParseSAUCResponseLite_FinalDuration 验证末包响应能解析出 audio_info.duration。
func TestParseSAUCResponseLite_FinalDuration(t *testing.T) {
	text, dur, isLast := ParseSAUCResponseLite(buildFinalFrame(5000))
	if !isLast {
		t.Error("want isLast")
	}
	if dur != 5000 {
		t.Errorf("duration=%d, want 5000", dur)
	}
	if text != "x" {
		t.Errorf("text=%q, want x", text)
	}
}
