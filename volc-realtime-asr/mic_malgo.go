//go:build mic

package main

import (
	"io"

	"github.com/gen2brain/malgo"
)

// MicSource 用 malgo(miniaudio) 采集 16k/单声道/16bit PCM，按 ~200ms/段实时产出。
//
// 注意：本文件仅在 `go build -tags mic` 下编译（cgo + malgo）。
// 本机无 gcc / 物理麦，未编译运行验证——按 malgo 官方 API 编写，接入时请在有 gcc 的机器上验证。
type MicSource struct {
	pr      *io.PipeReader
	pw      *io.PipeWriter
	device  *malgo.Device
	ctx     *malgo.Context
	segSize int
	rate    int
}

func newMicSource() (AudioSource, error) {
	const rate = 16000
	pr, pw := io.Pipe()

	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = uint32(rate)
	cfg.Alsa.NoMMap = 1

	// 采集回调：把 PCM 写进管道；Next() 从管道按段读出。
	onData := func(_, inputData []byte, frameCount uint32) {
		_, _ = pw.Write(inputData)
	}
	device, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{Data: onData})
	if err != nil {
		_ = ctx.Free()
		return nil, err
	}
	device.Start()

	return &MicSource{pr: pr, pw: pw, device: device, ctx: ctx, segSize: segBytes(rate), rate: rate}, nil
}

func (m *MicSource) SampleRate() int { return m.rate }

// Next 阻塞读到满一段（200ms）；管道关闭(Stop)即返回 last=true → 客户端发末包。
func (m *MicSource) Next() ([]byte, bool, error) {
	buf := make([]byte, m.segSize)
	if _, err := io.ReadFull(m.pr, buf); err != nil {
		return nil, true, nil // 管道关了 → 结束
	}
	return buf, false, nil
}

// Stop 关管道 → Next 返回 last → 触发末包（用户按回车结束采集时调用）。
func (m *MicSource) Stop() error { _ = m.pw.CloseWithError(io.EOF); return nil }

func (m *MicSource) Close() error {
	m.device.Stop()
	m.device.Uninit()
	_ = m.ctx.Free()
	_ = m.pr.Close()
	return nil
}
