// Package secc 实现 AICC 机密推理（JSC）信封加密，供临时对接真实加密网关使用。
//
// 按目标架构，SDK 最终是明文、加密在 proxy。本包仅用于验证，可整体删除。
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
