package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log"
	"time"

	"github.com/segmentio/kafka-go"
)

// UsageReporter 把每次识别的用量（末包 audio_info.duration）异步上报到 Kafka。
// 不在内存累计——每条识别结束即上报一条 (user, duration_ms)。
type UsageReporter struct {
	w *kafka.Writer // nil = 未配 Kafka，只打日志
}

// NewUsageReporter 按 brokers/topic 建异步 Kafka writer；brokers 为空则不上报（仅打日志）。
func NewUsageReporter(brokers []string, topic string) *UsageReporter {
	if len(brokers) == 0 || topic == "" {
		log.Printf("[usage] 未配置 kafka(brokers/topic)，用量仅打日志")
		return &UsageReporter{}
	}
	w := &kafka.Writer{
		Addr:                   kafka.TCP(brokers...),
		Topic:                  topic,
		AllowAutoTopicCreation: true,
	}
	log.Printf("[usage] kafka 已启用: brokers=%v topic=%s", brokers, topic)
	return &UsageReporter{w: w}
}

// Close 关闭 writer（刷掉异步队列）。进程退出时调用。
func (r *UsageReporter) Close() error {
	if r.w == nil {
		return nil
	}
	return r.w.Close()
}

// Report 把一次识别的用量上报 Kafka。由 Bridge 在连接结束时调用——
// 无论正常收到末包还是中途异常断开，durationMs 都取"最后收到的累计时长"。
func (r *UsageReporter) Report(userID string, durationMs int) {
	if durationMs <= 0 {
		return
	}
	log.Printf("[usage] user=%s duration=%dms (%.1fs)", userID, durationMs, float64(durationMs)/1000)
	if r.w == nil {
		return
	}
	msg, _ := json.Marshal(map[string]any{
		"user":        userID,
		"duration_ms": durationMs,
		"ts":          time.Now().UnixMilli(),
	})
	// 单独 goroutine 同步发送（带超时），不阻塞识别响应转发；Writer 本身并发安全。
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.w.WriteMessages(ctx, kafka.Message{Value: msg}); err != nil {
			log.Printf("[kafka] 发送失败: %v", err)
		}
	}()
}

// ParseSAUCResponseLite 最小本地 SAUC 响应解析（proxy 自包含，不依赖 sauc 包）。
// 返回 (识别文本, audio_info.duration(ms), 是否末包)。
func ParseSAUCResponseLite(msg []byte) (text string, durationMs int, isLast bool) {
	if len(msg) < 4 {
		return "", 0, false
	}
	headerSize := int(msg[0] & 0x0f)
	if len(msg) < headerSize*4 {
		return "", 0, false
	}
	messageType := msg[1] >> 4
	flags := msg[1] & 0x0f
	compression := msg[2] & 0x0f
	payload := msg[headerSize*4:]

	if flags&0x01 != 0 { // sequence
		if len(payload) < 4 {
			return "", 0, false
		}
		payload = payload[4:]
	}
	if flags&0x02 != 0 { // last package
		isLast = true
	}
	if flags&0x04 != 0 { // event
		if len(payload) < 4 {
			return text, durationMs, isLast
		}
		payload = payload[4:]
	}
	switch messageType {
	case 0x9: // SERVER_FULL_RESPONSE：跳过 payload_size
		if len(payload) < 4 {
			return text, durationMs, isLast
		}
		payload = payload[4:]
	case 0xF: // SERVER_ERROR_RESPONSE：跳过 code + payload_size
		if len(payload) < 8 {
			return text, durationMs, isLast
		}
		payload = payload[8:]
	}
	if len(payload) == 0 {
		return text, durationMs, isLast
	}

	// 仅 compression==1(gzip) 时解压；火山 SAUC 响应多为 compression=0（明文 JSON）
	var body []byte
	if compression == 1 {
		zr, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return text, durationMs, isLast
		}
		body, err = io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			return text, durationMs, isLast
		}
	} else {
		body = payload
	}

	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return text, durationMs, isLast
	}
	// 用量：audio_info.duration（ms，累计）
	if ai, ok := m["audio_info"].(map[string]any); ok {
		if d, ok := ai["duration"].(float64); ok {
			durationMs = int(d)
		}
	}
	// 文本：result.text
	if res, ok := m["result"].(map[string]any); ok {
		if t, ok := res["text"].(string); ok {
			text = t
		}
	}
	return text, durationMs, isLast
}
