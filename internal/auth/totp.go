package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

const recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

var b32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

func GenerateTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return b32NoPad.EncodeToString(raw), nil
}

func BuildTOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

func ComputeTOTP(secret string, t time.Time) (string, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := b32NoPad.DecodeString(cleaned)
	if err != nil {
		return "", errors.New("invalid TOTP secret")
	}
	counter := uint64(t.Unix() / 30)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])

	return fmt.Sprintf("%06d", code%1000000), nil
}

func VerifyTOTP(secret, code string, now time.Time) (int64, bool) {
	if secret == "" {
		return 0, false
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), " ", ""), "-", "")
	if len(normalized) != 6 {
		return 0, false
	}
	for _, delta := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		at := now.Add(delta)
		expected, err := ComputeTOTP(secret, at)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(normalized), []byte(expected)) == 1 {
			return at.Unix() / 30, true
		}
	}
	return 0, false
}

func hashRecoveryCode(code string, hmacSecret []byte) string {
	norm := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), "-", ""), " ", ""))
	mac := hmac.New(sha256.New, hmacSecret)
	mac.Write([]byte("outpost-recovery:"))
	mac.Write([]byte(norm))
	return hex.EncodeToString(mac.Sum(nil))
}

func GenerateRecoveryCodes(count int, hmacSecret []byte) ([]string, []string, error) {
	if count <= 0 {
		count = 8
	}
	plain := make([]string, 0, count)
	hashed := make([]string, 0, count)
	maxIdx := big.NewInt(int64(len(recoveryAlphabet)))
	for i := 0; i < count; i++ {
		var buf [8]byte
		for j := 0; j < 8; j++ {
			n, err := rand.Int(rand.Reader, maxIdx)
			if err != nil {
				return nil, nil, err
			}
			buf[j] = recoveryAlphabet[n.Int64()]
		}
		code := string(buf[:4]) + "-" + string(buf[4:])
		plain = append(plain, code)
		hashed = append(hashed, hashRecoveryCode(code, hmacSecret))
	}
	return plain, hashed, nil
}

func ConsumeRecoveryCode(hashed []string, input string, hmacSecret []byte) ([]string, bool) {
	target := hashRecoveryCode(input, hmacSecret)
	matchedIdx := -1
	for i, h := range hashed {
		if len(h) == len(target) && subtle.ConstantTimeCompare([]byte(h), []byte(target)) == 1 {
			matchedIdx = i
			break
		}
	}
	if matchedIdx == -1 {
		return hashed, false
	}
	remaining := make([]string, 0, len(hashed)-1)
	remaining = append(remaining, hashed[:matchedIdx]...)
	remaining = append(remaining, hashed[matchedIdx+1:]...)
	return remaining, true
}
