# volc-doubao-asr-proxy

火山豆包实时语音识别（AICC 机密推理）的**加解密代理服务**。

把 SDK 发来的**明文** SAUC 帧加密成 JSC 信封转给火山，把火山回的**密文**解密成明文回给 SDK。

```
SDK(明文) → [Higress] → 本代理(secc 加解密) → 火山机密推理(密文)
                        ↑ 加密 ↑ 解密
```

> 独立模块（与 SDK 分离）。加解密用 SDK 模块里的 `secc` 包，通过 `go.mod` 的 `replace` 引用本地 `../sauc_sdk_go`。

## 文件结构（按职责拆分）

| 文件 | 职责 |
|------|------|
| `main.go` | 服务入口：加载配置/公钥、启动 HTTP 服务、优雅退出 |
| `config.go` | 本地配置（`config.yaml`）读取与校验 |
| `bridge.go` | WebSocket 桥：升级连接、读 header、建 secc 会话、连火山、双向加解密泵 |
| `stats.go` | token 统计占位 + 最小 SAUC 响应解析 |
| `config.yaml` | 本地配置 |
| `server_pubkey.pem` | 服务端 RSA 公钥（跳过 RA 用） |
| `example/` | 明文 SDK 测试客户端（验证用） |

## 配置（`config.yaml`，走本地）

```yaml
listen: ":18080"               # proxy 监听地址
upstream_base: "wss://...volceapi.com/api/v3"   # 上游(火山) base；路径由 SDK 请求决定
pubkey_path: "server_pubkey.pem"                # 服务端公钥（跳过 RA）
```

- **`upstream_base` 只配到入口**，不带模型路径。proxy 把 **SDK 请求的 path**（如 `/sauc/bigmodel_async`）拼到 base 后面 = 完整目标 URL。
- 换模型/模式只改 SDK 的 URL path（如 `/sauc/bigmodel_nostream`），proxy 不用动。
- Flow B 走网关时，base 换成 `wss://app.cxmt.com/api/volc/aicc/doubao-asr-realtime/v1`。
- `api_key` / `endpoint` **不在这里**——由 SDK 经请求头 `X-Api-Key` / `X-Api-Resource-Id` 带入，proxy 转发给火山。

## 运行（在本目录 `volc-doubao-asr-proxy/` 下）

```bash
# 终端 1：启动 proxy
go run . -config config.yaml

# 终端 2：跑测试客户端
go run ./example -url ws://localhost:18080/sauc/bigmodel_async
```

## Docker 部署

多阶段构建（纯 Go，`CGO_ENABLED=0` 静态编译，alpine 运行）。`config.yaml` 和 `server_pubkey.pem` **用 volume 挂载**（不 bake 进镜像，改凭据/换环境不用重新 build）。

> 注意：proxy 的 `go.mod` 有 `replace github.com/example/sauc-sdk-go => ../sauc_sdk_go`，所以**构建上下文是 `demo/`**（同时含 proxy 和 sauc_sdk_go 两个模块），Dockerfile/compose 已按此配置。

**方式一：docker compose（推荐）**
```bash
cd volc-doubao-asr-proxy
docker compose up --build -d          # 首次或改了代码要 --build
docker compose logs -f                # 看日志
docker compose down                   # 停
```
改了 `config.yaml` / `server_pubkey.pem`：直接 `docker compose restart`（挂载，不用 rebuild）。

**方式二：纯 docker**
```bash
# 在 demo/ 下构建（上下文是 demo/）
docker build -t volc-doubao-asr-proxy -f volc-doubao-asr-proxy/Dockerfile .
# 运行（挂载配置 + 公钥，映射端口）
docker run -d --name asr-proxy -p 18080:18080 \
  -v "$PWD/volc-doubao-asr-proxy/config.yaml":/app/config.yaml:ro \
  -v "$PWD/volc-doubao-asr-proxy/server_pubkey.pem":/app/server_pubkey.pem:ro \
  volc-doubao-asr-proxy
```

**文件**
- `Dockerfile`：多阶段（golang:1.23-alpine 构建 → alpine:3.20 运行，含 ca-certificates）。
- `docker-compose.yml`：context=`..`（demo/），挂载 config/pubkey，映射 18080，`restart: unless-stopped`。
- `../.dockerignore`：排除 testdata/测试/其他模块，加速构建。

**端口/配置**：容器监听 `:18080`（config 里 `listen`）；连火山 `wss://` 需要 CA 证书（alpine 已装 `ca-certificates`）；Kafka brokers 在 `config.yaml` 里配真实地址。

## 设计要点

- **不做 RA**：服务端公钥本地加载（启动一次）。只要火山不轮换密钥即可用；长期需要再加回 RA 定时刷新。
- **自包含**：只 import `secc` 做加解密，不依赖 `sauc` 包；响应解析用 `stats.go` 里的最小实现。
- **加解密在 proxy**：SDK 永远明文；Higress/网关只转发。
- **token 统计**：`stats.go` 的 `CountStats` 目前以字符数占位，真实计量（字符/时长/模型 token）在此接入。
