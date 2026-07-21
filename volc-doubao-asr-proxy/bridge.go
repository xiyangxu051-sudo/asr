package main

import (
	"crypto/rsa"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/example/sauc-sdk-go/secc"
)

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// LoadPublicKey 读取 PEM 格式的服务端 RSA 公钥。
func LoadPublicKey(path string) (*rsa.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return secc.ParseRSAPublicKeyPEM(string(b))
}

// Handle 处理一条 SDK 连接：升级 WebSocket、读取 api_key/endpoint/user、
// 建立 secc 会话、连接火山、双向桥接。
func Handle(w http.ResponseWriter, r *http.Request, cfg *Config, pub *rsa.PublicKey, reporter *UsageReporter) {
	sdkConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[conn] upgrade 失败: %v", err)
		return
	}
	defer sdkConn.Close()

	// 火山凭据从 proxy 配置取（固定，不下发 SDK）；用户信息仍从握手头取。
	apiKey := cfg.APIKey
	endpoint := cfg.Endpoint
	userID := r.Header.Get("X-User-Id")
	if userID == "" {
		userID = "anonymous"
	}
	log.Printf("[conn] SDK 接入 from=%s path=%s endpoint=%s user=%s", r.RemoteAddr, r.URL.Path, endpoint, userID)

	sess, err := secc.NewSession(pub, secc.NewAESKey())
	if err != nil {
		log.Printf("[conn] 建会话失败: %v", err)
		return
	}

	target := strings.TrimRight(cfg.UpstreamBase, "/") + r.URL.Path
	log.Printf("[conn] 转发到 %s", target)
	volcConn, _, err := websocket.DefaultDialer.DialContext(r.Context(), target, AICCHeaders(apiKey, endpoint))
	if err != nil {
		log.Printf("[conn] 连火山失败: %v", err)
		return
	}
	defer volcConn.Close()
	log.Printf("[conn] 已连火山，开始加密桥接")

	Bridge(sdkConn, volcConn, sess, userID, reporter)
	log.Printf("[conn] 结束")
}

// AICCHeaders 组装连接火山机密推理网关的鉴权头。
func AICCHeaders(apiKey, endpoint string) http.Header {
	h := http.Header{}
	h.Set("X-Api-Resource-Id", endpoint)
	h.Set("X-Api-Request-Id", uuid.NewString())
	h.Set("X-Api-Connect-Id", uuid.NewString())
	h.Set("X-Api-Sequence", "-1")
	h.Set("X-Api-Key", apiKey)
	h.Set("Authorization", "Bearer "+apiKey)
	h.Set("X-AICC-Encryption-Enable", "true")
	h.Set("X-AICC-Encryption-SDK", "aicc")
	h.Set("X-AICC-Encryption-Version", "0.1.0")
	return h
}

// Bridge 双向桥接：SDK 明文 <-> 火山密文。任一方向出错即关闭两侧。
func Bridge(sdk, volc *websocket.Conn, sess *secc.Session, userID string, reporter *UsageReporter) {
	var once sync.Once
	closeAll := func() { once.Do(func() { _ = sdk.Close(); _ = volc.Close() }) }
	defer closeAll()

	// 记录最后收到的累计音频时长；连接结束时（无论正常末包还是异常断开）都上报一次。
	var lastDur int
	defer func() {
		if lastDur > 0 {
			reporter.Report(userID, lastDur)
		}
	}()

	// SDK -> 火山（加密）
	go func() {
		for {
			_, msg, err := sdk.ReadMessage()
			if err != nil {
				return
			}
			enc, err := sess.Encrypt(msg)
			if err != nil {
				log.Printf("[bridge] 加密失败: %v", err)
				closeAll()
				return
			}
			if err := volc.WriteMessage(websocket.BinaryMessage, enc); err != nil {
				closeAll()
				return
			}
		}
	}()

	// 火山 -> SDK（解密 + token 统计）
	for {
		_, msg, err := volc.ReadMessage()
		if err != nil {
			return
		}
		dec, err := sess.Decrypt(msg)
		if err != nil {
			log.Printf("[bridge] 解密失败: %v", err)
			return
		}
		if _, d, _ := ParseSAUCResponseLite(dec); d > 0 {
			lastDur = d // 增量/末包都带累计 duration，取最新值
		}
		if err := sdk.WriteMessage(websocket.BinaryMessage, dec); err != nil {
			return
		}
	}
}
