package sauc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
)

// defaultFullClientRequest 对应 Python DEFAULT_FULL_CLIENT_REQUEST。
var defaultFullClientRequest = map[string]any{
	"audio": map[string]any{
		"format": "wav", "codec": "raw", "rate": 16000, "bits": 16, "channel": 1,
	},
	"request": map[string]any{
		"model_name": "bigmodel",
	},
}

// buildFullRequestPayload 构造首包 JSON，逻辑与 Python _build_full_request_payload 一致：
// 默认体深合并 full_client_request_overrides，再按非 nil 的显式参数覆盖 request 字段。
// （不发送 user 字段——与 Python AICC SDK 一致。）
func (c *Client) buildFullRequestPayload() map[string]any {
	payload := deepMerge(defaultFullClientRequest, c.opts.fullClientRequestOverrides)
	req, _ := payload["request"].(map[string]any)
	if req == nil {
		req = map[string]any{}
	}

	o := c.opts
	if o.modelName != nil {
		req["model_name"] = *o.modelName
	}
	if o.enableNonstream != nil {
		req["enable_nonstream"] = *o.enableNonstream
	}
	if o.enableItn != nil {
		req["enable_itn"] = *o.enableItn
	}
	if o.enablePunc != nil {
		req["enable_punc"] = *o.enablePunc
	}
	if o.enableDdc != nil {
		req["enable_ddc"] = *o.enableDdc
	}
	if o.showUtterances != nil {
		req["show_utterances"] = *o.showUtterances
	}
	if o.resultType != nil {
		req["result_type"] = *o.resultType
	}
	if o.enableAccelerateText != nil {
		req["enable_accelerate_text"] = *o.enableAccelerateText
	}
	if o.vadSegmentDuration != nil {
		req["vad_segment_duration"] = *o.vadSegmentDuration
	}

	payload["request"] = req
	return payload
}

// deepMerge 递归合并 override 到 base（对应 Python _deep_merge_dict）。
func deepMerge(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if existing, ok := out[k].(map[string]any); ok {
			if vm, ok := v.(map[string]any); ok {
				out[k] = deepMerge(existing, vm)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// buildFullClientRequest 构造首包（全量客户端请求）。
//
// 布局：header(4B) + seq(4B,大端) + payloadSize(4B,大端) + gzip(JSON)
func (c *Client) buildFullClientRequest(seq int32) ([]byte, error) {
	header := defaultRequestHeader() // 正序

	payloadBytes, err := json.Marshal(c.buildFullRequestPayload())
	if err != nil {
		return nil, fmt.Errorf("marshal full request: %w", err)
	}
	compressed, err := gzipCompress(payloadBytes)
	if err != nil {
		return nil, fmt.Errorf("gzip full request: %w", err)
	}

	buf := bytes.NewBuffer(header.bytes())
	if err := binary.Write(buf, binary.BigEndian, seq); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.BigEndian, uint32(len(compressed))); err != nil {
		return nil, err
	}
	buf.Write(compressed)
	return buf.Bytes(), nil
}

// buildAudioOnlyRequest 构造音频包（纯音频请求）。
//
// 布局：header(4B) + seq(4B,大端) + payloadSize(4B,大端) + gzip(音频片段)
//
// 末包：序列标志置为 NEG_WITH_SEQUENCE，并把 seq 取负发给服务端作为结束信号。
func buildAudioOnlyRequest(seq int32, segment []byte, isLast bool) ([]byte, error) {
	h := defaultRequestHeader()
	h.messageType = msgClientAudioOnly
	if isLast {
		h.messageTypeSpecificFlags = flagNegWithSequence
		seq = -seq
	} else {
		h.messageTypeSpecificFlags = flagPositiveSequence
	}

	compressed, err := gzipCompress(segment)
	if err != nil {
		return nil, fmt.Errorf("gzip audio segment: %w", err)
	}

	buf := bytes.NewBuffer(h.bytes())
	if err := binary.Write(buf, binary.BigEndian, seq); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.BigEndian, uint32(len(compressed))); err != nil {
		return nil, err
	}
	buf.Write(compressed)
	return buf.Bytes(), nil
}

func gzipCompress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
