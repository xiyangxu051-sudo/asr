# sauc-sdk-go

火山引擎流式语音识别大模型（SAUC）的**明文** WebSocket 客户端 SDK（Go）。

只做 SAUC 二进制协议的组帧/解帧 + gzip 压缩，**不做任何加解密**。加解密由链路后方的代理服务承担：

```
本 SDK (明文 SAUC)  ->  Higress (网关/鉴权)  ->  WebSocket 代理 (JSC 加解密 + token 统计)  ->  火山大模型
```

## 目录结构

```
sauc-sdk-go/                        模块: github.com/example/sauc-sdk-go
├── go.mod
├── sauc/                           明文 SDK（不含任何加密）
│   ├── protocol.go                 协议常量 + 4 字节请求头
│   ├── request.go                  首包 / 音频包组帧
│   ├── response.go                 响应解析
│   ├── audio.go                    音频读取 / WAV 解析 / 分包
│   ├── options.go                  函数选项
│   ├── client.go                   Client + Execute + 三段式(Connect/SendAudio/Close)
│   └── *_test.go                   单测 + 本地 mock 集成测试
├── secc/                           JSC 机密推理信封加密（独立参考包，供 proxy 复用）
│   ├── secc.go                     RA + RSA-OAEP/AES-GCM 信封加解密
│   ├── secc_test.go + testdata/    真实帧解密回归测试
│   └── README.md                   加解密流程详解 + 完整代码
├── example/                        便捷示例：Execute(file) 一把梭识别文件
└── threestage/                     三段式示例：Connect/SendAudio/Close（外部喂音频）
```

> SDK（`sauc`）保持明文、不含加密；`secc` 是加解密参考包。
> **加解密代理服务是独立模块**，在 `../volc-doubao-asr-proxy/`（通过 `go.mod` 的 `replace` 引用本 SDK 模块）。详见 [secc/README.md](secc/README.md)。

> `sauc` 与 `secc` 互相独立：SDK（`sauc` 包）保持纯明文，`secc` 是供 proxy 复用的加密参考包，SDK 不导入它。详见 [secc/README.md](secc/README.md)。

## 用法

两种用法，都返回 `Stream`、都走同一条 SAUC 协议（**proxy 的用量统计对两种都一样**）。

### 方式一：`Execute(file)` —— 一把梭，读文件识别

```go
client, err := sauc.NewClient(
    sauc.WithBaseURL("ws://your-proxy-or-gateway"), // 自动补 /sauc/bigmodel_async
    sauc.WithAPIKey("..."),     // 连 proxy 时：proxy 用自己 config 里的凭据，这里会被忽略
    sauc.WithEndpoint("..."),
)

stream, err := client.Execute(ctx, "audio.wav") // 读文件→建连→发首包→分段发音频→末包
for resp := range stream.Responses() {
    fmt.Println(resp.ResultText())
}
if err := stream.Err(); err != nil { log.Fatal(err) }
```

### 方式二：三段式 `Connect / SendAudio / Close` —— 接受外部实时音频

适合音频来自**麦克风 / 网络流 / 任意外部源**的场景——调用方自己决定分段和节奏。

```go
sess, err := client.Connect(ctx)            // 1) 建连 + 首包
defer sess.Close()

go func() {                                 // 2) 外部喂音频（任意来源，调用方控分段/节奏）
    for /* 每段音频 chunk */ {
        sess.SendAudio(chunk, false)        //    isLast=false：普通音频包
    }
    sess.SendAudio(lastChunk, true)         //    isLast=true：末包（seq 取负，结束信号）
}()

for resp := range sess.Responses() {        // 并发收结果（边喂边出字）
    fmt.Println(resp.ResultText())
}
if err := sess.Err(); err != nil { log.Fatal(err) }
```

- **`SendAudio` 不带节奏**：分段大小、何时发送完全由调用方控制（麦克实时产、文件按 200ms 切等）。
- **收发并发**：`Connect` 就启动接收泵，可边喂音频边读 `Responses()`。
- **`Execute` 就是三段式的便捷封装**：读文件 → `Connect` → 按段 `SendAudio`（带 200ms 节奏）→ 末包。

## 运行示例

```bash
cd sauc_sdk_go
go mod tidy

# 方式一：Execute（文件，一把梭）
go run ./example --base-url ws://localhost:18080 --api-key x --endpoint y --file converted.wav

# 方式二：三段式（外部喂音频，这里用文件模拟实时流入）
go run ./threestage --base-url ws://localhost:18080 --file converted.wav
```

> 连 proxy 时：proxy 用自己的 `config.yaml` 里的 `api_key`/`endpoint`，命令行上的 `--api-key`/`--endpoint` 会被 proxy 忽略。

## 说明

- **模块路径** `github.com/example/sauc-sdk-go` 是占位符，接入时全局替换为你们自己的仓库路径。
- **非 wav 输入**会调用 `ffmpeg` 转码（不会删除原文件，与某些参考实现不同）。
- **并发**：`Client` 可被多个 goroutine 复用，每次 `Execute` / `Connect` 都建立独立连接与序号，互不干扰。
- **取消**：传入的 `ctx` 取消后会关闭底层连接，立即中断收发。
