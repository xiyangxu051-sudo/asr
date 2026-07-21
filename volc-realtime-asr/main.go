package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

// 实时语音采集 ASR。
//
//	文件模式（默认，可验证）：go run . -file <wav>
//	麦克风模式：go run -tags mic . -mic   （需 gcc + malgo + 物理麦）
func main() {
	url := flag.String("url", "ws://localhost:18080/sauc/bigmodel_async", "proxy url")
	user := flag.String("user", "realtime-user", "X-User-Id（用量归因）")
	useMic := flag.Bool("mic", false, "麦克风采集（需 go build -tags mic + gcc + 物理麦）")
	file := flag.String("file", "C:/Users/shaofeng.wu/Desktop/demo/converted_short.wav", "文件模式音频")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var src AudioSource
	var err error
	if *useMic {
		src, err = newMicSource()
	} else {
		src, err = NewWavFileSource(*file)
	}
	if err != nil {
		log.Fatalf("音源: %v", err)
	}
	defer src.Close()

	c := NewClient(*url, *user)
	fmt.Println("实时识别中（麦克模式按回车结束 / Ctrl+C 退出）...")

	// 麦克模式：回车 → 结束采集（触发末包）；文件模式：源自然结束。
	runDone := make(chan error, 1)
	go func() { runDone <- c.Run(ctx, src, onText) }()

	if *useMic {
		go func() {
			bufio.NewReader(os.Stdin).ReadString('\n') // 等回车
			_ = src.Stop()
		}()
	}

	if err := <-runDone; err != nil {
		log.Printf("结束: %v", err)
	}
}

// onText 实时回调：增量原地刷新，末包换行打印最终。
func onText(text string, isLast bool) {
	if isLast {
		fmt.Printf("\r最终: %s\n", text)
		return
	}
	if text != "" {
		fmt.Printf("\r%s", text) // 原地刷新增量文本
	}
}
