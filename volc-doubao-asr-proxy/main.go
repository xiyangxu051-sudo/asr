// Command volc-doubao-asr-proxy 是火山豆包实时语音识别(机密推理) 的加解密代理服务。
//
// 把 SDK 发来的明文 SAUC 帧加密成 JSC 信封转给火山，把火山回的密文解密成明文回给 SDK。
//
//	SDK(明文) → [Higress] → 本代理(secc 加解密) → 火山机密推理(密文)
//
// 配置走本地 config.yaml；服务端公钥本地加载（不做 RA）；
// api_key / endpoint 由 SDK 经请求头 X-Api-Key / X-Api-Resource-Id 带入。
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	configPath := flag.String("config", "config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("[proxy] 加载配置失败: %v", err)
	}
	pub, err := LoadPublicKey(cfg.PubkeyPath)
	if err != nil {
		log.Fatalf("[proxy] 加载公钥 %s 失败: %v", cfg.PubkeyPath, err)
	}
	log.Printf("[proxy] 启动: listen=%s -> %s{path} ; pubkey=%d-bit (无 RA)", cfg.Listen, cfg.UpstreamBase, pub.Size()*8)

	mux := http.NewServeMux()
	reporter := NewUsageReporter(cfg.Kafka.Brokers, cfg.Kafka.Topic)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { Handle(w, r, cfg, pub, reporter) })

	srv := &http.Server{Addr: cfg.Listen, Handler: mux}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[proxy] 监听失败: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Printf("[proxy] 退出中...")
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
	_ = reporter.Close() // 刷掉 Kafka 异步队列
}
