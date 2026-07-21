// volc-realtime-asr：实时语音采集 → 流式 ASR（明文，连 proxy）。
// 独立模块，不复用旧 SDK。SAUC v1 协议在此自包含实现。
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// SAUC 协议常量
const (
	msgClientFullRequest byte = 0b0001
	msgClientAudioOnly   byte = 0b0010
	flagPositiveSequence byte = 0b0001
	flagNegWithSequence  byte = 0b0011
)

// headerBytes 生成 4 字节请求头：(V1<<4)|1, (mt<<4)|flags, (JSON<<4)|GZIP, 0x00
func headerBytes(msgType, flags byte) []byte {
	return []byte{0x11, (msgType << 4) | flags, 0x11, 0x00}
}

func gzipCompress(data []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(data)
	_ = w.Close()
	return buf.Bytes()
}

// buildFullRequest 首包：header + seq(大端) + size(大端) + gzip(JSON)
func buildFullRequest(seq int32, payload map[string]any) []byte {
	body, _ := json.Marshal(payload)
	gz := gzipCompress(body)
	buf := bytes.NewBuffer(headerBytes(msgClientFullRequest, flagPositiveSequence))
	_ = binary.Write(buf, binary.BigEndian, seq)
	_ = binary.Write(buf, binary.BigEndian, uint32(len(gz)))
	buf.Write(gz)
	return buf.Bytes()
}

// buildAudioRequest 音频包；末包 flags=NEG_WITH_SEQUENCE 且 seq 取负
func buildAudioRequest(seq int32, chunk []byte, isLast bool) []byte {
	flags := flagPositiveSequence
	if isLast {
		flags = flagNegWithSequence
		seq = -seq
	}
	gz := gzipCompress(chunk)
	buf := bytes.NewBuffer(headerBytes(msgClientAudioOnly, flags))
	_ = binary.Write(buf, binary.BigEndian, seq)
	_ = binary.Write(buf, binary.BigEndian, uint32(len(gz)))
	buf.Write(gz)
	return buf.Bytes()
}

// parseResponse 从服务端响应取 文本 / 是否末包（尽力解析，结构异常返回已解析部分）
func parseResponse(msg []byte) (text string, isLast bool, err error) {
	if len(msg) < 4 {
		return "", false, fmt.Errorf("msg too short")
	}
	headerSize := int(msg[0] & 0x0f)
	if len(msg) < headerSize*4 {
		return "", false, fmt.Errorf("bad header size")
	}
	flags := msg[1] & 0x0f
	mt := msg[1] >> 4
	comp := msg[2] & 0x0f
	p := msg[headerSize*4:]
	if flags&0x01 != 0 && len(p) >= 4 {
		p = p[4:]
	}
	if flags&0x02 != 0 {
		isLast = true
	}
	if flags&0x04 != 0 && len(p) >= 4 {
		p = p[4:]
	}
	switch mt {
	case 0x9:
		if len(p) >= 4 {
			p = p[4:]
		}
	case 0xF:
		if len(p) >= 8 {
			p = p[8:]
		}
	}
	if len(p) == 0 {
		return "", isLast, nil
	}
	var body []byte
	if comp == 1 {
		zr, e := gzip.NewReader(bytes.NewReader(p))
		if e != nil {
			return "", isLast, nil
		}
		body, _ = io.ReadAll(zr)
		_ = zr.Close()
	} else {
		body = p
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return "", isLast, nil
	}
	if r, ok := m["result"].(map[string]any); ok {
		if t, ok := r["text"].(string); ok {
			text = t
		}
	}
	return text, isLast, nil
}
