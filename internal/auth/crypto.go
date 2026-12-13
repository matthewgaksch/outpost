package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

const (
	encPrefixV1 = "enc:v1:"
	encPrefixV2 = "enc:v2:"
)

// v1 keys were SHA-256 of the panel secret, which also signs session tokens.
func deriveSecretKeyV1(secret []byte) []byte {
	sum := sha256.Sum256(secret)
	return sum[:]
}

// v2 keys are derived with a purpose label, so the encryption key is
// independent of every other use of the panel secret.
func deriveSecretKeyV2(secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("gaksch-outpost/secret-encryption/v2"))
	return mac.Sum(nil)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// EncryptSecret encrypts plaintext with AES-256-GCM under a key derived from key.
func EncryptSecret(key []byte, plaintext string) (string, error) {
	if plaintext == "" || len(key) == 0 {
		return plaintext, nil
	}
	gcm, err := newGCM(deriveSecretKeyV2(key))
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefixV2 + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret decrypts values encrypted by EncryptSecret (v2) or by earlier
// versions (v1), passing through legacy plaintext.
func DecryptSecret(key []byte, stored string) (string, error) {
	var derived []byte
	var payload string
	switch {
	case strings.HasPrefix(stored, encPrefixV2):
		payload = strings.TrimPrefix(stored, encPrefixV2)
		derived = deriveSecretKeyV2(key)
	case strings.HasPrefix(stored, encPrefixV1):
		payload = strings.TrimPrefix(stored, encPrefixV1)
		derived = deriveSecretKeyV1(key)
	default:
		return stored, nil
	}
	if len(key) == 0 {
		return "", errors.New("encryption key unavailable")
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", err
	}
	gcm, err := newGCM(derived)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
