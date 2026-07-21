# secc —— AICC 机密推理（JSC）信封加密

`secc` 实现火山引擎 AICC 机密推理的 JSC（Jeddak Secure Channel）信封加密，已**被真实机密推理网关验证通过**（Go 加密 → 火山解密 → 正确识别）。

它是后续 proxy 要做的那层加解密的现成核心——proxy = `secc` + WebSocket 桥。**SDK（`sauc` 包）保持明文，不含任何加密**；`secc` 是独立参考包，供 proxy 复用。

> 协议无文档，本文与代码均通过对 Python `bytedance.jeddak_secure_channel` 逐文件阅读 + 真实抓包对齐得出，并已通过离线回归测试和真实端点 live 测试双重验证。

---

## 1. 它解决什么问题

火山 AICC 机密推理端点（`*apigateway-cn-beijing.volceapi.com` + `ep-xxx`）**强制密文传输**：直接发明文 SAUC 帧会被拒。必须用 JSC 把每个 SAUC 帧包成加密信封再上送。

完整数据流：

```
┌─────────┐  明文 SAUC   ┌─────────┐  明文 SAUC   ┌───────┐  加密信封(JSC)  ┌────────────┐
│ Go SDK  │ ───────────► │ Higress │ ───────────► │ proxy │ ──────────────► │ 火山机密推理 │
│(明文优先)│              │ (网关)  │              │(secc) │ ◄────────────── │  (TEE)     │
└─────────┘  ◄─────────── └─────────┘  ◄─────────── └───────┘   加密信封      └────────────┘
            明文 SAUC                  明文 SAUC
```

- **SDK 侧**：始终明文（`sauc` 包不含任何加密）。
- **proxy 侧**：长期使用。proxy 收 SDK 的明文帧 → `secc.Encrypt` → 转发火山；火山回的加密帧 → `secc.Decrypt` → 明文回 SDK。`secc` 包即 proxy 的 crypto 核心。

---

## 2. 加密通道建立的三阶段

### 阶段 ①：RA 远程证明 —— 换取服务端 RSA 公钥

握手是一次普通 HTTPS POST（**Bearer 鉴权，无 V4 签名**——因为本配置不带 ak/sk，Python 端走 `attest_server_local` 分支）。

**请求**（`secc.FetchPublicKey`）：
```
POST https://<网关host>/v1/security/token
Content-Type: application/json
timestamp: <UTC 秒>
Authorization: Bearer <api_key>

{"Nonce":"<16 个十六进制字符>"}
```

RA URL 由网关 wss 地址派生（`secc.DeriveRAURL`）：`wss://` → `https://`，取 `scheme://host` + `/v1/security/token`。
真实抓包值：
```
wss://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/api/v3
  → https://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/v1/security/token
```

**响应**（HTTP 200，JSON）：
```jsonc
{
  "Result": {
    "rar": {                          // cluster key，这里叫 "rar"
      "evidence": "...",
      "token": "...",                 // JWT 形式的远程证明报告（客户端可忽略验证）
      "key_info": {
        "rar_pub_key": "...",
        "pub_key_info": "-----BEGIN PUBLIC KEY-----\n...\n-----END PUBLIC KEY-----",  // ← 取这个
        "service_key": "...",
        "timestamp": "...",
        "rar_signature": "...",
        "version": "..."
      }
    }
  },
  "ResponseMetadata": { ... }
}
```

`pub_key_info` 是 **RSA-4096 公钥 PEM**。代码遍历 `Result` 的第一个 cluster 取 `key_info.pub_key_info`（兼容 `ResponseResult` 兜底）。

> **RA 验证可跳过**：Python 客户端对 JWT/Merkle/report_data 的校验是 best-effort（失败也照用公钥）。`secc` 同样只取公钥、不做证明校验。功能上完全够用，安全性上依赖网络层（TLS）保证 RA 端点可信。

### 阶段 ②：生成会话 AES-256 密钥

每次会话（每次 `Execute` / proxy 的每条连接）用 `secc.NewAESKey()` 随机生成 **32 字节** AES-256 密钥。整个会话的**所有出站帧加密**和**所有入站帧解密**都复用这一把。

### 阶段 ③：逐帧信封加密

对**每一个** SAUC 二进制帧（首包配置 + 每个音频包），`secc.Session.Encrypt` 做两件事：

1. **AES-256-GCM 加密明文**：
   - 随机生成 12 字节 nonce；
   - `gcm.Seal` 得到 `ciphertext || tag`（tag 16 字节）；
   - **拆开**：`ciphertext = sealed[:n-16]`，`mac = sealed[n-16:]`（与 Python 一致：密文与 tag 分离存储）。
2. **RSA-OAEP(SHA-256) 包 AES 密钥**：用阶段①的公钥加密 32 字节 AES key → 512 字节密文（4096-bit RSA）。
3. **组装信封 JSON**（标准 base64）：
   ```json
   {"nonce":"<12B b64>","mac":"<16B b64>","key":"<512B b64>","ciphertext":"<明文等长 b64>"}
   ```

这个 JSON 字符串的 UTF-8 字节就是真正上送到 WebSocket 的二进制消息（`BinaryMessage`）。**每一帧都自带 `key` 字段**（RSA 包好的 AES key），所以服务端能逐帧独立解密。

### 解密（服务端响应）

服务端响应是同样格式的信封 JSON，但**不带 `key` 字段**（它用客户端那把 AES key 加密）。`secc.Session.Decrypt`：

1. 解析 JSON，base64 解码出 `nonce`(12B)、`mac`(16B)、`ciphertext`；
2. 拼回 `sealed = ciphertext || mac`；
3. `gcm.Open(nonce, sealed)` → 明文 SAUC 响应帧；
4. 交给上层 `parseResponse` 解析。

---

## 3. 线格式与参数速查

### 信封字段（真实抓包，首包）

| 字段 | base64 长度 | 解码字节数 | 含义 |
|------|------------|-----------|------|
| `nonce` | 16 | 12 | AES-GCM nonce（每帧随机） |
| `mac` | 24 | 16 | GCM 认证 tag |
| `key` | 684 | 512 | RSA-4096 OAEP(AES key) 密文 |
| `ciphertext` | 与明文相关 | = 明文字节数 | AES-GCM 密文（不含 tag） |

> base64 长度 = `ceil(字节数/3)*4`。例：12B → 16，16B → 24，512B → 684。

### 算法参数

| 组件 | 参数 |
|------|------|
| 对称 | AES-256-GCM，key=32B，nonce=12B，tag=16B，无 AAD |
| 非对称 | RSA-4096，OAEP（hash=SHA-256，MGF1=SHA-256，label=nil） |
| 编码 | 标准 base64（`encoding/base64.StdEncoding`） |
| 序列化 | JSON，字段顺序 `nonce,mac,key,ciphertext`（key 在响应中省略） |
| nonce（RA 请求） | 16 个十六进制字符 |

### 关键兼容性细节（踩坑点）

1. **GCM 密文与 tag 必须分离**：Go 的 `gcm.Seal` 返回 `ct||tag`，要手动切；Python `cryptography` 的 `encryptor.update/finalize` + `.tag` 本就分离。错配会签名校验失败。
2. **RSA 必须用 OAEP 而非 PKCS1**：`rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, key, nil)`。
3. **每帧都重复发 `key`**：不是只首帧协商一次。
4. **JSON 紧凑无空格**：Go `json.Marshal` 默认紧凑，与 Python `separators=(",",":")` 一致；base64 内容不含 `<>` 等 HTML 字符，无需关 HTML 转义。

---

## 4. 与 Python `jeddak_secure_channel` 的对应

| 流程 | Python | `secc` |
|------|--------|--------|
| RA 取公钥 | `ra.attest_server_local` + `ClientSessionKey.load` | `FetchPublicKey` + `ParseRSAPublicKeyPEM` |
| 会话密钥 | `AesKey.generate()`（每 `_SessionContext` 一次） | `NewAESKey()`（每 `Execute` 一次） |
| 加密 | `ClientSessionKey.encrypt_stream`（AES-GCM + RSA 包 key） | `Session.Encrypt` |
| 解密 | `ResponseKey.decrypt` | `Session.Decrypt` |
| 线格式 | `EncryptedMessage.serialize` | `envelope` + `json.Marshal` |

---

## 5. 验证证据

**离线对齐**（`secc_test.go`，无需网络）：用真实抓包的会话 AES key 解密一条**真实服务端加密帧**，结果与 Python 解密的明文**逐字节一致**（80B）。这证明 Go 的 AES-GCM/信封解析与线格式完全对齐。

**Live 验证**（曾用独立 demo 连真实端点）：Go + secc 连 `ep-xxx`，5 秒音频被正确识别为 _"您好，这里是技术支持中心，请问您。"_，`is_last=true`。证明 Go 加密被火山机密推理网关接受。

---

## 6. 在 proxy 中如何用

proxy 是一个 WebSocket 服务，每条上游连接对应一次会话：

```go
// 建连时（每条 SDK 连接）
pub, _ := secc.FetchPublicKey(ctx, raURL, apiKey)        // RA（可缓存，定期刷新）
sess, _ := secc.NewSession(pub, secc.NewAESKey())        // 会话密钥

// SDK -> 火山（明文帧加密）
plainFrame := readFromSDK()
cipherWire, _ := sess.Encrypt(plainFrame)
writeToVolcengine(cipherWire)

// 火山 -> SDK（加密帧解密）
cipherWire := readFromVolcengine()
plainFrame, _ := sess.Decrypt(cipherWire)
writeToSDK(plainFrame)

// token 统计：解密后 parseResponse 取 payload_msg 的 usage/utterances
```

proxy 的其余职责（连接映射、流式背压、token 统计、Higress 鉴权）见整体架构设计。

---

## 7. 完整代码

> 文件：`secc/secc.go`（无第三方依赖，仅 Go 标准库）

```go
// Package secc 实现 AICC 机密推理（JSC）信封加密，供临时对接真实加密网关使用。
//
// 按目标架构，SDK 最终是明文、加密在 proxy。本包既用于验证，也是 proxy 的加密核心。
//
// 算法（与 Python jeddak_secure_channel 对齐）：
//   - 会话生成一把 AES-256 密钥（32B）
//   - 每帧：AES-256-GCM 加密明文（nonce 12B / tag 16B，分离）
//   - 每帧：RSA-OAEP(SHA-256) 加密 AES 密钥（用服务端公钥）
//   - 线格式 JSON：{"nonce","mac","key","ciphertext"}，均为标准 base64
package secc

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	aesKeyLen   = 32
	gcmNonceLen = 12
	gcmTagLen   = 16
)

// PublicKey 是 RSA 公钥的别名，避免调用方直接依赖 crypto/rsa。
type PublicKey = rsa.PublicKey

// Session 持有会话密钥：服务端 RSA 公钥 + 一次性 AES-256 密钥。
type Session struct {
	pub    *rsa.PublicKey
	aesKey []byte
}

// envelope 是 JSC 信封的线格式（字段顺序与 Python 端一致）。
type envelope struct {
	Nonce      string `json:"nonce"`
	Mac        string `json:"mac"`
	Key        string `json:"key,omitempty"`
	Ciphertext string `json:"ciphertext"`
}

// NewSession 用已有公钥和 AES 密钥构造会话。
func NewSession(pub *rsa.PublicKey, aesKey []byte) (*Session, error) {
	if len(aesKey) != aesKeyLen {
		return nil, fmt.Errorf("secc: aes key must be %d bytes, got %d", aesKeyLen, len(aesKey))
	}
	if pub == nil {
		return nil, fmt.Errorf("secc: nil public key")
	}
	k := make([]byte, aesKeyLen)
	copy(k, aesKey)
	return &Session{pub: pub, aesKey: k}, nil
}

// NewAESKey 生成 32 字节随机 AES 密钥。
func NewAESKey() []byte {
	k := make([]byte, aesKeyLen)
	_, _ = io.ReadFull(rand.Reader, k)
	return k
}

// AESKey 返回会话 AES 密钥（用于本地解密/调试）。
func (s *Session) AESKey() []byte { return s.aesKey }

// Encrypt 把明文 SAUC 帧加密成信封 JSON（上线字节）。
func (s *Session) Encrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(s.aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcmNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	// gcm.Seal 返回 ciphertext || tag；Python 端 ciphertext 与 tag(mac) 分离存储
	sealed := gcm.Seal(nil, nonce, plaintext, nil)
	ct := sealed[:len(sealed)-gcmTagLen]
	tag := sealed[len(sealed)-gcmTagLen:]

	// RSA-OAEP(SHA-256) 加密 AES 密钥
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, s.pub, s.aesKey, nil)
	if err != nil {
		return nil, fmt.Errorf("secc: rsa encrypt: %w", err)
	}

	env := envelope{
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Mac:        base64.StdEncoding.EncodeToString(tag),
		Key:        base64.StdEncoding.EncodeToString(wrapped),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// Decrypt 把信封 JSON 解密回明文 SAUC 帧（用于服务端响应）。
func (s *Session) Decrypt(wire []byte) ([]byte, error) {
	var env envelope
	if err := json.Unmarshal(wire, &env); err != nil {
		return nil, fmt.Errorf("secc: envelope json: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("secc: bad nonce b64: %w", err)
	}
	tag, err := base64.StdEncoding.DecodeString(env.Mac)
	if err != nil {
		return nil, fmt.Errorf("secc: bad mac b64: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("secc: bad ciphertext b64: %w", err)
	}
	if len(nonce) != gcmNonceLen {
		return nil, fmt.Errorf("secc: bad nonce len %d", len(nonce))
	}
	if len(tag) != gcmTagLen {
		return nil, fmt.Errorf("secc: bad mac len %d", len(tag))
	}

	block, err := aes.NewCipher(s.aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sealed := append(ct, tag...)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("secc: gcm open: %w", err)
	}
	return plain, nil
}

// ---- 远程证明（RA）：用 Bearer token 换取服务端 RSA 公钥 ----

type raCluster struct {
	KeyInfo struct {
		PubKeyInfo string `json:"pub_key_info"`
	} `json:"key_info"`
}

type raResp struct {
	Result         map[string]raCluster `json:"Result"`
	ResponseResult map[string]raCluster `json:"ResponseResult"`
}

// FetchPublicKey 向 RA 端点 POST 换取服务端 RSA 公钥。
// 对应 Python ra.attest_server_local（Bearer 直连，无 V4 签名）。
func FetchPublicKey(ctx context.Context, raURL, authToken string) (*rsa.PublicKey, error) {
	body, _ := json.Marshal(map[string]string{"Nonce": newNonce()})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("timestamp", strconv.FormatInt(time.Now().UTC().Unix(), 10))
	req.Header.Set("Authorization", "Bearer "+authToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("secc: ra request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("secc: ra status %d: %s", resp.StatusCode, string(raw))
	}

	var rr raResp
	if err := json.Unmarshal(raw, &rr); err != nil {
		return nil, fmt.Errorf("secc: ra json: %w", err)
	}
	clusters := rr.Result
	if len(clusters) == 0 {
		clusters = rr.ResponseResult
	}
	var pemStr string
	for _, c := range clusters {
		pemStr = c.KeyInfo.PubKeyInfo
		break
	}
	if pemStr == "" {
		return nil, fmt.Errorf("secc: no pub_key_info in ra response: %s", string(raw))
	}
	return ParseRSAPublicKeyPEM(pemStr)
}

// ParseRSAPublicKeyPEM 解析 PEM 格式的 RSA 公钥。
func ParseRSAPublicKeyPEM(pemStr string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("secc: invalid PEM public key")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		// 少数情况下可能是 PKCS1
		if pub, err2 := x509.ParsePKCS1PublicKey(block.Bytes); err2 == nil {
			return pub, nil
		}
		return nil, fmt.Errorf("secc: parse public key: %w", err)
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("secc: not an RSA public key")
	}
	return pub, nil
}

// DeriveRAURL 把 SAUC 网关 wss 地址转成 RA HTTPS 地址。
// 与 Python AICCConfig 一致：wss->https，取 scheme://host + /v1/security/token。
func DeriveRAURL(wsURL string) (string, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return "", err
	}
	scheme := u.Scheme
	if scheme == "wss" {
		scheme = "https"
	} else if scheme == "ws" {
		scheme = "http"
	}
	return scheme + "://" + u.Host + "/v1/security/token", nil
}

// newNonce 生成 16 个十六进制字符（对齐 Python generate_nonce）。
func newNonce() string {
	b := make([]byte, 8)
	_, _ = io.ReadFull(rand.Reader, b)
	return hex.EncodeToString(b)[:16]
}
```

**测试**：`secc/secc_test.go`（含真实帧解密回归），`testdata/` 为抓取的 ground truth。

**用法**：见上文「在 proxy 中如何用」一节（RA + 加密 + 解密）。
