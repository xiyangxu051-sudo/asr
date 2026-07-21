package secc

import (
	"bytes"
	"crypto/rsa"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return b
}

func mustTrim(t *testing.T, b []byte) []byte {
	return bytes.TrimRight(b, "\r\n ")
}

// TestParseRealPublicKey 能解析抓到的真实服务端公钥，且为 4096-bit RSA。
func TestParseRealPublicKey(t *testing.T) {
	pemStr := string(mustTrim(t, mustRead(t, "server_pubkey.pem")))
	pub, err := ParseRSAPublicKeyPEM(pemStr)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if pub.Size() != 512 { // 512 bytes == 4096 bits
		t.Errorf("pub size = %d bytes, want 512 (4096-bit)", pub.Size())
	}
}

// TestDecrypt_RealServerFrame 用抓到的会话 AES key 解密一条真实服务端加密帧，
// 结果必须与 Python 端解密出的明文字节完全一致。
// 这是 Go 密码学实现与真实线格式对齐的关键证据（无需网络）。
func TestDecrypt_RealServerFrame(t *testing.T) {
	aesHex := mustTrim(t, mustRead(t, "aes_key.hex"))
	aesKey, err := hex.DecodeString(string(aesHex))
	if err != nil {
		t.Fatalf("decode aes hex: %v", err)
	}
	if len(aesKey) != aesKeyLen {
		t.Fatalf("aes key len = %d, want %d", len(aesKey), aesKeyLen)
	}

	pub, err := ParseRSAPublicKeyPEM(string(mustTrim(t, mustRead(t, "server_pubkey.pem"))))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(pub, aesKey)
	if err != nil {
		t.Fatal(err)
	}

	wire := mustRead(t, "inbound_000_encrypted_wire.bin")
	want := mustRead(t, "inbound_000_decrypted_saoc.bin")

	got, err := s.Decrypt(wire)
	if err != nil {
		t.Fatalf("decrypt real server frame: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("decrypted bytes mismatch:\n got  (%d bytes) %x\n want (%d bytes) %x", len(got), got, len(want), want)
	} else {
		t.Logf("OK: Go decrypted real server frame, %d bytes match Python output", len(got))
	}
}

// TestEncrypt_RoundTrip 用真实公钥+AES key 加密一段明文再解密，验证自洽。
func TestEncrypt_RoundTrip(t *testing.T) {
	pub, err := ParseRSAPublicKeyPEM(string(mustTrim(t, mustRead(t, "server_pubkey.pem"))))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(pub, NewAESKey())
	if err != nil {
		t.Fatal(err)
	}
	plaintext := mustRead(t, "outbound_000_plaintext_saoc.bin")

	wire, err := s.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	// 校验信封字段
	if !bytes.Contains(wire, []byte(`"nonce":`)) ||
		!bytes.Contains(wire, []byte(`"mac":`)) ||
		!bytes.Contains(wire, []byte(`"key":`)) ||
		!bytes.Contains(wire, []byte(`"ciphertext":`)) {
		t.Errorf("envelope missing fields: %s", wire)
	}

	back, err := s.Decrypt(wire)
	if err != nil {
		t.Fatalf("decrypt own output: %v", err)
	}
	if !bytes.Equal(back, plaintext) {
		t.Errorf("round-trip mismatch")
	}
	t.Logf("OK: encrypt->decrypt round trip, %d bytes", len(back))
}

// TestDeriveRAURL 校验 wss 网关地址到 RA 地址的转换。
func TestDeriveRAURL(t *testing.T) {
	got, err := DeriveRAURL("wss://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/api/v3")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/v1/security/token"
	if got != want {
		t.Errorf("ra url = %q, want %q", got, want)
	}
}

// 编译期保证 *rsa.PublicKey 用到了（避免 unused 警告路径）。
var _ = (*rsa.PublicKey)(nil)
