// SAUC 明文客户端示例（参数对齐 Python AICC SDK：base_url / api_key / endpoint）。
//
//	go run ./example --base-url ws://... --api-key K --endpoint ep-xxx --file a.wav
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/example/sauc-sdk-go/sauc"
)

func main() {
	baseURL := flag.String("base-url", "", "网关 base_url（会自动补 /sauc/bigmodel_async）")
	apiKey := flag.String("api-key", "", "api_key")
	endpoint := flag.String("endpoint", "", "endpoint（兼作 X-Api-Resource-Id）")
	file := flag.String("file", "", "音频文件路径 (required)")
	flag.Parse()

	if *file == "" || *baseURL == "" || *apiKey == "" || *endpoint == "" {
		log.Fatal("--base-url --api-key --endpoint --file 均必填")
	}

	logFile, err := os.OpenFile("run.log", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		log.Fatalf("open run.log: %v", err)
	}
	defer logFile.Close()
	log.SetOutput(io.MultiWriter(os.Stdout, logFile))

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	client, err := sauc.NewClient(
		sauc.WithBaseURL(*baseURL),
		sauc.WithAPIKey(*apiKey),
		sauc.WithEndpoint(*endpoint),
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
		b, _ := json.MarshalIndent(resp, "", "  ")
		log.Printf("response #%d: %s", count, b)
		last = resp
	}

	if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("stream ended with error: %v", err)
	}
	if last != nil {
		log.Printf("done: %d responses, final text=%q is_last=%v", count, last.ResultText(), last.IsLastPackage)
	} else {
		log.Printf("done: %d responses", count)
	}
}
