package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"time"
)

// AudioSource 实时音频源：Next 阻塞返回下一段音频（segSize 字节），
// last=true 表示音源结束（触发末包）。实时节奏由源自己控制（文件源 sleep、麦源天然）。
type AudioSource interface {
	SampleRate() int // 采样率（首包 audio.rate 用）
	Next() (chunk []byte, last bool, err error)
	Stop() error // 信号"结束采集"：文件源 no-op；麦源关管道→Next 返回 last→发末包
	Close() error
}

// segBytes 每段字节数：单声道 16bit，200ms
func segBytes(sampleRate int) int { return sampleRate * 2 * 200 / 1000 }

// ---- 文件源（可验证：把 wav 整文件按实时节奏切片喂出）----

// WavFileSource 读 wav 文件，按 ~200ms/段 实时产出（用于无麦环境验证流式逻辑）。
type WavFileSource struct {
	data    []byte // 整个 wav（含头），与文件 SDK 一致
	pos     int
	segSize int
	rate    int
}

func NewWavFileSource(path string) (*WavFileSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rate, err := wavSampleRate(data)
	if err != nil {
		return nil, err
	}
	return &WavFileSource{data: data, segSize: segBytes(rate), rate: rate}, nil
}

func (s *WavFileSource) SampleRate() int { return s.rate }

func (s *WavFileSource) Next() ([]byte, bool, error) {
	time.Sleep(200 * time.Millisecond) // 模拟实时节奏
	if s.pos >= len(s.data) {
		return nil, true, nil
	}
	end := s.pos + s.segSize
	if end > len(s.data) {
		end = len(s.data)
	}
	chunk := s.data[s.pos:end]
	s.pos = end
	return chunk, s.pos >= len(s.data), nil
}

func (s *WavFileSource) Stop() error  { return nil } // 文件源自然结束，无需主动停
func (s *WavFileSource) Close() error { return nil }

// wavSampleRate 从 wav 字节取采样率（遍历子块找 fmt）。
func wavSampleRate(d []byte) (int, error) {
	if len(d) < 12 || !bytes.Equal(d[:4], []byte("RIFF")) || !bytes.Equal(d[8:12], []byte("WAVE")) {
		return 0, errors.New("not a wav file")
	}
	pos := 12
	for pos+8 <= len(d) {
		id := d[pos : pos+4]
		sz := binary.LittleEndian.Uint32(d[pos+4 : pos+8])
		body := d[pos+8 : pos+8+int(sz)]
		if bytes.Equal(id, []byte("fmt ")) && len(body) >= 8 {
			return int(binary.LittleEndian.Uint32(body[4:8])), nil
		}
		pos += 8 + int(sz)
		if sz%2 == 1 {
			pos++
		}
	}
	return 0, errors.New("fmt chunk not found")
}
