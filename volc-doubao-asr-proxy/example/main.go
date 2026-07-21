// Command example 是打本地 proxy 的明文 SDK 测试客户端（验证加密桥用）。
//
// 启动顺序（在本目录 volc-doubao-asr-proxy/ 下）：
//
//  1. go run . -config config.yaml
//  2. go run ./example -url ws://localhost:18080
//
// 客户端把 api_key / endpoint 经请求头带给 proxy，自身只发/收明文 SAUC。
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/example/sauc-sdk-go/sauc"
)

func main() {
	proxyBase := flag.String("url", "ws://localhost:18080", "proxy base_url（会自动补 /sauc/bigmodel_async）")
	file := flag.String("file", "C:/Users/shaofeng.wu/Desktop/demo/converted.wav", "音频文件")
	apiKey := flag.String("api-key", "1f289444-cd5a-4dcc-bd0d-ea05b8d9e5cf", "火山 api_key")
	endpoint := flag.String("endpoint", "ep-20260605134154-mzz1m3s", "火山 endpoint")
	user := flag.String("user", "test-user-001", "假用户 ID（经 X-User-Id 头带入 proxy，用于按时长计费）")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// SDK 走明文：api_key/endpoint 经 AICC 请求头（X-Api-Key / X-Api-Resource-Id）带给 proxy；
	// 假用户经 X-User-Id 头带入（过渡期 SDK 自带；以后由 Higress 鉴权后注入，SDK 不用带）。
	client, err := sauc.NewClient(
		sauc.WithBaseURL(*proxyBase),
		sauc.WithAPIKey(*apiKey),
		sauc.WithEndpoint(*endpoint),
		sauc.WithExtraHeader("X-User-Id", *user),
	)
	if err != nil {
		log.Fatalf("new client: %v", err)
	}

	stream, err := client.Execute(ctx, *file)
	if err != nil {
		log.Fatalf("execute: %v", err)
	}

	count := 0
	var last *sauc.Response
	for resp := range stream.Responses() {
		count++
		last = resp
		text := resp.ResultText()
		preview := text
		if len([]rune(preview)) > 50 {
			preview = string([]rune(preview)[:50]) + "…"
		}
		log.Printf("[client] #%d is_last=%v text=%q", count, resp.IsLastPackage, preview)
	}
	if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("流式错误: %v", err)
	}
	if last != nil {
		log.Printf("[client] 完成: %d 条响应, 最终文本=%q", count, last.ResultText())
	}
}
