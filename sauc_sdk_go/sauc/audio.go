package sauc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

// wavInfo 仅保留计算分包大小所需的字段。
type wavInfo struct {
	channels  uint16
	sampWidth int // 每采样字节数（bits/8）
	frameRate uint32
}

// isWav 通过 RIFF/WAVE 标识粗判是否为 wav。
func isWav(data []byte) bool {
	return len(data) >= 12 &&
		bytes.Equal(data[0:4], []byte("RIFF")) &&
		bytes.Equal(data[8:12], []byte("WAVE"))
}

// parseWav 遍历 RIFF 子块，从 "fmt " 取声道/位宽/采样率。支持非标准块顺序。
func parseWav(data []byte) (*wavInfo, error) {
	if len(data) < 12 {
		return nil, errors.New("invalid wav: too short")
	}
	if !isWav(data) {
		return nil, errors.New("invalid wav: not RIFF/WAVE")
	}

	info := &wavInfo{}
	foundFmt := false
	pos := 12 // 第一个子块从偏移 12 开始
	for pos+8 <= len(data) {
		id := data[pos : pos+4]
		size := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		bodyStart := pos + 8
		bodyEnd := bodyStart + int(size)
		if bodyEnd > len(data) {
			bodyEnd = len(data)
		}
		body := data[bodyStart:bodyEnd]

		if bytes.Equal(id, []byte("fmt ")) && len(body) >= 16 {
			audioFormat := binary.LittleEndian.Uint16(body[0:2])
			if audioFormat != 1 { // 仅支持 PCM
				return nil, fmt.Errorf("unsupported wav audio format %d (only PCM=1)", audioFormat)
			}
			info.channels = binary.LittleEndian.Uint16(body[2:4])
			info.frameRate = binary.LittleEndian.Uint32(body[4:8])
			bits := binary.LittleEndian.Uint16(body[14:16])
			info.sampWidth = int(bits) / 8
			foundFmt = true
			break // fmt 块在前，拿到即可
		}

		pos += 8 + int(size)
		if size%2 == 1 { // RIFF 块按偶数字节对齐
			pos++
		}
	}
	if !foundFmt {
		return nil, errors.New("invalid wav: fmt chunk not found")
	}
	return info, nil
}

// readAudio 读取音频文件。wav 直接返回；非 wav 用 ffmpeg 转 16k/单声道/pcm_s16le。
//
// 注意：与某些参考实现不同，这里不会删除原始文件。
func readAudio(path string) ([]byte, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read audio file: %w", err)
	}
	if isWav(content) {
		return content, nil
	}
	return convertToWav(path)
}

// convertToWav 调用 ffmpeg 转码到标准 PCM wav。
func convertToWav(path string) ([]byte, error) {
	cmd := exec.Command("ffmpeg",
		"-v", "quiet", "-y", "-i", path,
		"-acodec", "pcm_s16le", "-ac", "1",
		"-ar", strconv.Itoa(defaultSampleRate),
		"-f", "wav", "-",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg convert failed: %w; stderr=%s", err, stderr.String())
	}
	if out.Len() == 0 {
		return nil, errors.New("ffmpeg produced no output")
	}
	return out.Bytes(), nil
}

// segmentSize 按每包音频时长计算每包字节数：
//
//	sizePerSec = channels * sampWidth * frameRate
//	segmentSize = sizePerSec * durationMs / 1000
func segmentSize(info *wavInfo, durationMs int) int {
	sizePerSec := int(info.channels) * info.sampWidth * int(info.frameRate)
	return sizePerSec * durationMs / 1000
}

// splitAudio 按固定字节数切片。整个 wav（含头部）会被分片发送，与火山协议参考实现一致。
func splitAudio(data []byte, size int) [][]byte {
	if size <= 0 || len(data) == 0 {
		return nil
	}
	var segments [][]byte
	for i := 0; i < len(data); i += size {
		end := i + size
		if end > len(data) {
			end = len(data)
		}
		segments = append(segments, data[i:end])
	}
	return segments
}
