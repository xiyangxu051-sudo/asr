# ===== 构建阶段 =====
# 多阶段构建：纯 Go（无 cgo），静态编译。
FROM golang:1.23-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct GOSUMDB=off CGO_ENABLED=0 GOOS=linux
WORKDIR /src

# 构建上下文是 demo/（同时含本模块和它 replace 的 sauc_sdk_go）
COPY sauc_sdk_go/         ./sauc_sdk_go/
COPY volc-doubao-asr-proxy/ ./volc-doubao-asr-proxy/

WORKDIR /src/volc-doubao-asr-proxy
# -trimpath -ldflags="-s -w" 去调试信息、缩体积
RUN go build -trimpath -ldflags="-s -w" -o /out/proxy .

# ===== 运行阶段（最小镜像） =====
FROM alpine:3.20
# ca-certificates：连火山 wss:// 需要；tzdata：时区
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/proxy /app/proxy

# config.yaml 和 server_pubkey.pem 用 volume 挂载（不 bake 进镜像，便于改凭据/换环境）
EXPOSE 18080
ENTRYPOINT ["/app/proxy"]
CMD ["-config", "config.yaml"]
