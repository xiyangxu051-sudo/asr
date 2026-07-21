//go:build !mic

package main

import "errors"

// newMicSource 麦克风采集——默认未编译。
// 启用：go build -tags mic（需 gcc + malgo + 物理麦克风）。
func newMicSource() (AudioSource, error) {
	return nil, errors.New("麦克风采集未编译；用 `go build -tags mic`（需 gcc + malgo）")
}
