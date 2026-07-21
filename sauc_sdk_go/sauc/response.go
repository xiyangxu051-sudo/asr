package sauc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// Response 是一条 SAUC 服务端响应。
type Response struct {
	Code            int32          `json:"code"`             // 错误码，0 表示正常
	Event           int32          `json:"event"`            // 事件
	IsLastPackage   bool           `json:"is_last_package"`  // 是否末包
	PayloadSequence int32          `json:"payload_sequence"` // 负载序号
	PayloadSize     uint32         `json:"payload_size"`     // 负载字节数
	PayloadMsg      map[string]any `json:"payload_msg"`      // 识别结果（解析后的 JSON）
}

// IsTerminal 判断该响应是否表示会话结束（末包或出错）。
func (r *Response) IsTerminal() bool {
	return r.IsLastPackage || r.Code != 0
}

// ResultText 便捷取出识别文本（result.text），没有则返回空串。
func (r *Response) ResultText() string {
	if r.PayloadMsg == nil {
		return ""
	}
	result, ok := r.PayloadMsg["result"].(map[string]any)
	if !ok {
		return ""
	}
	if text, ok := result["text"].(string); ok {
		return text
	}
	return ""
}

// parseResponse 按 SAUC 二进制协议反解一帧服务端响应。
//
// 解压/JSON 解析失败时按"尽力而为"返回已解析字段，不中断流；
// 仅当帧结构本身不合法（长度不足）时返回错误。
func parseResponse(msg []byte) (*Response, error) {
	if len(msg) < 4 {
		return nil, fmt.Errorf("message too short: %d bytes", len(msg))
	}

	resp := &Response{}
	headerSize := int(msg[0] & 0x0f) // 以 4 字节为单位
	if len(msg) < headerSize*4 {
		return nil, fmt.Errorf("invalid header size %d (msg only %d bytes)", headerSize, len(msg))
	}
	messageType := msg[1] >> 4
	flags := msg[1] & 0x0f
	serialization := msg[2] >> 4
	compression := msg[2] & 0x0f

	payload := msg[headerSize*4:]

	// 序列标志位决定附加字段
	if flags&0x01 != 0 { // 有 sequence
		if len(payload) < 4 {
			return nil, fmt.Errorf("payload too short for sequence")
		}
		resp.PayloadSequence = int32(binary.BigEndian.Uint32(payload[:4]))
		payload = payload[4:]
	}
	if flags&0x02 != 0 { // 末包
		resp.IsLastPackage = true
	}
	if flags&0x04 != 0 { // 有 event
		if len(payload) < 4 {
			return nil, fmt.Errorf("payload too short for event")
		}
		resp.Event = int32(binary.BigEndian.Uint32(payload[:4]))
		payload = payload[4:]
	}

	// 消息类型决定 code/size 字段
	switch messageType {
	case msgServerFullResponse:
		if len(payload) < 4 {
			return nil, fmt.Errorf("payload too short for full response size")
		}
		resp.PayloadSize = binary.BigEndian.Uint32(payload[:4])
		payload = payload[4:]
	case msgServerErrorResponse:
		if len(payload) < 8 {
			return nil, fmt.Errorf("payload too short for error response")
		}
		resp.Code = int32(binary.BigEndian.Uint32(payload[:4]))
		resp.PayloadSize = binary.BigEndian.Uint32(payload[4:8])
		payload = payload[8:]
	}

	if len(payload) == 0 {
		return resp, nil
	}

	// 解压（尽力而为）
	if compression == compressionGzip {
		r, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return resp, nil
		}
		decompressed, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			return resp, nil
		}
		payload = decompressed
	}

	// 解析 JSON（尽力而为）
	if serialization == serializationJSON && len(payload) > 0 {
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err == nil {
			resp.PayloadMsg = m
		}
	}

	return resp, nil
}
