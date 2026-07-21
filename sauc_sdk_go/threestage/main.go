// Command threestage 演示 sauc_sdk_go 的三段式 API：
//
//	Connect（建连+首包） → SendAudio×N（外部喂音频） → Close。
//
// 这里用 wav 文件按 200ms 切片"模拟外部音频流入"。
// 实际可把喂音频的部分换成麦克风 / 网络流 / 任意来源——SDK 只管 Connect/SendAudio/Close。
//
// 用法：
//
//	go run ./threestage --base-url ws://localhost:18080 --file a.wav
//
// 注：连 proxy 时，api_key/endpoint 已在 proxy 配置里固定，这里的值会被 proxy 忽略（随便填）。
// 输入音频需 16k/单声道/16bit wav（与首包声明的格式一致）。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/sauc-sdk-go/sauc"
)

func main() {
	baseURL := flag.String("base-url", "ws://localhost:18080", "proxy/网关 base_url（自动补 /sauc/bigmodel_async）")
	apiKey := flag.String("api-key", "ignored-by-proxy", "api_key（连 proxy 时被忽略，凭据在 proxy 配置）")
	endpoint := flag.String("endpoint", "ignored-by-proxy", "endpoint（连 proxy 时被忽略）")
	file := flag.String("file", "C:/Users/shaofeng.wu/Desktop/demo/converted_short.wav", "音频文件(wav 16k/mono/16bit)")
	chunkMs := flag.Int("chunk-ms", 200, "每段音频时长(ms)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client, err := sauc.NewClient(sauc.WithBaseURL(*baseURL), sauc.WithAPIKey(*apiKey), sauc.WithEndpoint(*endpoint))
	if err != nil {
		log.Fatalf("new client: %v", err)
	}

	content, err := os.ReadFile(*file)
	if err != nil {
		log.Fatalf("read file: %v", err)
	}

	// 1) 建连 + 首包
	sess, err := client.Connect(ctx)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer sess.Close()
	log.Printf("已连接，开始喂音频（模拟外部流入）...")

	// 2) 外部喂音频：按 chunkMs 切片（16k/mono/16bit → 32B/ms），末段 isLast=true
	chunkSize := 16000 * 2 * *chunkMs / 1000
	go func() {
		for i := 0; i < len(content); i += chunkSize {
			end := i + chunkSize
			if end > len(content) {
				end = len(content)
			}
			isLast := end == len(content)
			if err := sess.SendAudio(content[i:end], isLast); err != nil {
				log.Printf("sendAudio: %v", err)
				return
			}
			if !isLast {
				time.Sleep(time.Duration(*chunkMs) * time.Millisecond) // 模拟实时节奏
			}
		}
	}()

	// 并发收结果（实时）
	count := 0
	var last *sauc.Response
	for resp := range sess.Responses() {
		count++
		last = resp
		fmt.Printf("\r%s", resp.ResultText()) // 原地刷新增量
	}
	fmt.Println()
	if err := sess.Err(); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("err: %v", err)
	}
	if last != nil {
		log.Printf("完成: %d 条响应, 最终=%q is_last=%v", count, last.ResultText(), last.IsLastPackage)
	}
}
