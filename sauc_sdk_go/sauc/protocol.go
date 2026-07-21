// Package sauc 是火山引擎流式语音识别大模型（SAUC）的明文 WebSocket 客户端 SDK。
//
// 它只负责按 SAUC 自定义二进制协议组帧/解帧 + gzip 压缩，不做任何加解密。
// 加解密由链路后方的代理服务（Higress -> 代理 -> 火山）承担。
package sauc

// 协议版本（请求头第 0 字节高 4 位）。
const protocolVersionV1 byte = 0b0001

// 消息类型（请求头第 1 字节高 4 位）。
const (
	msgClientFullRequest   byte = 0b0001 // 客户端全量请求（首包，含配置 JSON）
	msgClientAudioOnly     byte = 0b0010 // 客户端纯音频请求
	msgServerFullResponse  byte = 0b1001 // 服务端全量响应
	msgServerErrorResponse byte = 0b1111 // 服务端错误响应
)

// 序列标志（请求头第 1 字节低 4 位）。
const (
	flagNoSequence       byte = 0b0000 // 无序
	flagPositiveSequence byte = 0b0001 // 正序（发送中）
	flagNegativeSequence byte = 0b0010 // 负序（末包）
	flagNegWithSequence  byte = 0b0011 // 负序带序号（末包，需服务端确认）
)

// 序列化方式（请求头第 2 字节高 4 位）。
const (
	serializationNone byte = 0b0000
	serializationJSON byte = 0b0001
)

// 压缩方式（请求头第 2 字节低 4 位）。
const (
	compressionNone byte = 0b0000
	compressionGzip byte = 0b0001
)

// 默认音频采样率。
const defaultSampleRate = 16000

// requestHeader 是 SAUC 协议固定的 4 字节请求头。
//
// 字节布局：
//
//	byte0: (协议版本 << 4) | 1   // 低 4 位 = 1，表示头部占 1 个字（4 字节）
//	byte1: (消息类型 << 4) | 序列标志
//	byte2: (序列化方式 << 4) | 压缩方式
//	byte3: 保留字节
type requestHeader struct {
	messageType              byte
	messageTypeSpecificFlags byte
	serializationType        byte
	compressionType          byte
	reserved                 byte
}

func defaultRequestHeader() requestHeader {
	return requestHeader{
		messageType:              msgClientFullRequest,
		messageTypeSpecificFlags: flagPositiveSequence,
		serializationType:        serializationJSON,
		compressionType:          compressionGzip,
		reserved:                 0x00,
	}
}

func (h requestHeader) bytes() []byte {
	return []byte{
		(protocolVersionV1 << 4) | 1,
		(h.messageType << 4) | h.messageTypeSpecificFlags,
		(h.serializationType << 4) | h.compressionType,
		h.reserved,
	}
}
