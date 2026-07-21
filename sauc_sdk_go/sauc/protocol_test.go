package sauc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"io"
	"testing"
)

// ---- 测试辅助函数（只在测试构建中编译，不会进入库）----

// makeWavBytes 生成一段指定毫秒数的 16k/单声道/16bit PCM 静音 WAV。
// 用 44 字节标准头 + 全零采样，供 parseWav / 分包测试使用。
func makeWavBytes(durationMs int) []byte {
	const sampleRate = 16000
	numSamples := sampleRate * durationMs / 1000
	data := make([]byte, numSamples*2) // 静音（全 0）

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16)) // PCM subchunk size
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*1*2)) // byte rate
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))              // block align
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))             // bits per sample
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

// gunzip 解压。
func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gunzip new: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("gunzip read: %v", err)
	}
	_ = r.Close()
	return out
}

// buildServerResponse 构造一条 SERVER_FULL_RESPONSE 帧（带序列号）。
//
// 布局：header(4B) + seq(4B,大端) + payloadSize(4B,大端) + gzip(JSON)
// 末包把序列标志 bit1 置位。
func buildServerResponse(seq int32, isLast bool, payload map[string]any) []byte {
	flags := byte(0x01) // 序列存在
	if isLast {
		flags |= 0x02
	}
	header := [4]byte{
		(protocolVersionV1 << 4) | 1,
		(msgServerFullResponse << 4) | flags,
		(serializationJSON << 4) | compressionGzip,
		0x00,
	}
	payloadBytes, _ := json.Marshal(payload)
	gz, _ := gzipCompress(payloadBytes)

	buf := bytes.NewBuffer(header[:])
	_ = binary.Write(buf, binary.BigEndian, seq)
	_ = binary.Write(buf, binary.BigEndian, uint32(len(gz)))
	buf.Write(gz)
	return buf.Bytes()
}

// buildServerError 构造一条 SERVER_ERROR_RESPONSE 帧（无序列号）。
//
// 布局：header(4B) + code(4B,大端) + payloadSize(4B,大端) + gzip(JSON)
func buildServerError(code int32, payload map[string]any) []byte {
	const flags byte = 0x00 // 错误响应不带序列号
	header := [4]byte{
		(protocolVersionV1 << 4) | 1,
		(msgServerErrorResponse << 4) | flags,
		(serializationJSON << 4) | compressionGzip,
		0x00,
	}
	payloadBytes, _ := json.Marshal(payload)
	gz, _ := gzipCompress(payloadBytes)

	buf := bytes.NewBuffer(header[:])
	_ = binary.Write(buf, binary.BigEndian, code)
	_ = binary.Write(buf, binary.BigEndian, uint32(len(gz)))
	buf.Write(gz)
	return buf.Bytes()
}

// ---- 单元测试 ----

func TestParseWav_Synthetic(t *testing.T) {
	wav := makeWavBytes(1000) // 1s
	info, err := parseWav(wav)
	if err != nil {
		t.Fatalf("parseWav: %v", err)
	}
	if info.channels != 1 || info.sampWidth != 2 || info.frameRate != 16000 {
		t.Errorf("wav info = %+v, want channels=1 sampWidth=2 frameRate=16000", info)
	}
}

func TestSegmentation(t *testing.T) {
	wav := makeWavBytes(1000) // 44 头 + 32000 数据 = 32044 字节
	info, err := parseWav(wav)
	if err != nil {
		t.Fatal(err)
	}
	seg := segmentSize(info, 200) // 1*2*16000*200/1000 = 6400
	if seg != 6400 {
		t.Fatalf("segment size = %d, want 6400", seg)
	}
	segs := splitAudio(wav, seg)
	if len(segs) != 6 { // 32044 / 6400 = 5 余 44
		t.Fatalf("segments = %d, want 6", len(segs))
	}
	if len(segs[0]) != 6400 {
		t.Errorf("first segment len = %d, want 6400", len(segs[0]))
	}
	if wantLast := 32044 - 5*6400; len(segs[5]) != wantLast {
		t.Errorf("last segment len = %d, want %d", len(segs[5]), wantLast)
	}
}

func TestSplitAudio_Boundaries(t *testing.T) {
	if splitAudio(nil, 100) != nil {
		t.Error("nil data should yield nil")
	}
	if splitAudio(make([]byte, 10), 0) != nil {
		t.Error("size<=0 should yield nil")
	}
	segs := splitAudio(make([]byte, 10), 4) // 4+4+2
	if len(segs) != 3 || len(segs[2]) != 2 {
		t.Errorf("got %v", segs)
	}
}

// parseResponse 与 buildServerResponse 往返一致。
func TestParseResponse_RoundTrip(t *testing.T) {
	resp := buildServerResponse(int32(7), false, map[string]any{
		"result": map[string]any{"text": "你好"},
	})
	got, err := parseResponse(resp)
	if err != nil {
		t.Fatalf("parseResponse: %v", err)
	}
	if got.PayloadSequence != 7 {
		t.Errorf("seq = %d, want 7", got.PayloadSequence)
	}
	if got.IsLastPackage {
		t.Error("should not be last")
	}
	if got.Code != 0 {
		t.Errorf("code = %d, want 0", got.Code)
	}
	if got.ResultText() != "你好" {
		t.Errorf("text = %q, want 你好", got.ResultText())
	}
	if got.IsTerminal() {
		t.Error("non-last/non-error full response should NOT be terminal")
	}
}

func TestParseResponse_LastPackage(t *testing.T) {
	last := buildServerResponse(1, true, map[string]any{"result": map[string]any{"text": "x"}})
	got, err := parseResponse(last)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsLastPackage {
		t.Error("want IsLastPackage")
	}
	if !got.IsTerminal() {
		t.Error("last package must be terminal")
	}
}

func TestParseResponse_Error(t *testing.T) {
	errFrame := buildServerError(int32(1001), map[string]any{"message": "boom"})
	got, err := parseResponse(errFrame)
	if err != nil {
		t.Fatal(err)
	}
	if got.Code != 1001 {
		t.Errorf("code = %d, want 1001", got.Code)
	}
	if !got.IsTerminal() {
		t.Error("error response must be terminal")
	}
	if msg, _ := got.PayloadMsg["message"].(string); msg != "boom" {
		t.Errorf("message = %v", got.PayloadMsg)
	}
}

func TestBuildFullClientRequest_Framing(t *testing.T) {
	c := &Client{opts: defaultOptions()}
	frame, err := c.buildFullClientRequest(int32(1))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if frame[0] != (protocolVersionV1<<4)|1 {
		t.Errorf("byte0 = %#x", frame[0])
	}
	if mt := frame[1] >> 4; mt != msgClientFullRequest {
		t.Errorf("message type = %#x, want %#x", mt, msgClientFullRequest)
	}
	if f := frame[1] & 0x0f; f != flagPositiveSequence {
		t.Errorf("flags = %#x, want %#x", f, flagPositiveSequence)
	}
	if seq := int32(binary.BigEndian.Uint32(frame[4:8])); seq != 1 {
		t.Errorf("seq = %d, want 1", seq)
	}
	size := binary.BigEndian.Uint32(frame[8:12])
	gz := frame[12 : 12+int(size)]
	var p map[string]any
	if err := json.Unmarshal(gunzip(t, gz), &p); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	req, _ := p["request"].(map[string]any)
	if req["model_name"] != "bigmodel" {
		t.Errorf("model = %v, want bigmodel", req["model_name"])
	}
	audio, _ := p["audio"].(map[string]any)
	if audio["rate"] != float64(16000) || audio["channel"] != float64(1) || audio["bits"] != float64(16) {
		t.Errorf("audio = %+v", audio)
	}
}

func TestBuildAudioOnlyRequest_LastFlagSeqNegative(t *testing.T) {
	frame, err := buildAudioOnlyRequest(int32(5), []byte("segment-data"), true)
	if err != nil {
		t.Fatal(err)
	}
	if mt := frame[1] >> 4; mt != msgClientAudioOnly {
		t.Errorf("message type = %#x, want audio-only", mt)
	}
	if f := frame[1] & 0x0f; f != flagNegWithSequence {
		t.Errorf("flags = %#x, want NEG_WITH_SEQUENCE", f)
	}
	if seq := int32(binary.BigEndian.Uint32(frame[4:8])); seq != -5 {
		t.Errorf("seq = %d, want -5", seq)
	}
}
