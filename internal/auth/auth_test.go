package auth

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
)

func TestHashAndJWT(t *testing.T) {
	hash, err := HashPassword("secret123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword(hash, "secret123") {
		t.Fatal("expected password to verify")
	}
	if VerifyPassword(hash, "wrong") {
		t.Fatal("expected wrong password to fail")
	}

	u := &models.User{ID: "u1", Username: "operator", Role: models.RoleAdmin}
	secret := []byte("0123456789abcdef0123456789abcdef")
	tok, err := GenerateToken(secret, u)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	claims, err := ParseToken(secret, tok)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	if claims.UserID != "u1" || claims.Role != models.RoleAdmin {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestPermissionMatrix(t *testing.T) {
	database, err := db.OpenPath(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	admin := &models.User{ID: "admin-1", Username: "admin", Email: "a@example.test", PasswordHash: "x", Role: models.RoleAdmin}
	owner := &models.User{ID: "user-1", Username: "owner", Email: "o@example.test", PasswordHash: "x", Role: models.RoleUser}
	friend := &models.User{ID: "user-2", Username: "friend", Email: "f@example.test", PasswordHash: "x", Role: models.RoleUser}
	stranger := &models.User{ID: "user-3", Username: "stranger", Email: "s@example.test", PasswordHash: "x", Role: models.RoleUser}
	for _, u := range []*models.User{admin, owner, friend, stranger} {
		if err := database.CreateUser(u); err != nil {
			t.Fatal(err)
		}
	}

	srv := &models.Server{
		ID: "s1", ShortID: "abcd1234", Name: "SMP", Game: "minecraft-java", Variant: "paper",
		Version: "1.21.4", Port: 25565, Protocol: "tcp", MemoryMB: 2048, CPULimit: 2, OwnerID: owner.ID,
	}
	if err := database.CreateServer(srv); err != nil {
		t.Fatal(err)
	}
	if err := database.SetServerPermissions(srv.ID, friend.ID, []string{PermConsoleRead, PermPower, "invalid.perm"}); err != nil {
		t.Fatal(err)
	}

	if !HasPermission(database, admin, srv, PermSettings) {
		t.Fatal("admin should have all permissions")
	}
	if !HasPermission(database, owner, srv, PermSubusers) {
		t.Fatal("owner should have all permissions")
	}
	if !HasPermission(database, friend, srv, PermPower) {
		t.Fatal("friend should have granted power permission")
	}
	if HasPermission(database, friend, srv, PermFilesWrite) {
		t.Fatal("friend should not have files.write")
	}
	if HasPermission(database, stranger, srv, PermConsoleRead) {
		t.Fatal("stranger should have no permissions")
	}
}

func TestRateLimiterAndTokenVersion(t *testing.T) {
	rl := NewRateLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		if !rl.Allow("1.2.3.4") {
			t.Fatalf("attempt %d should be allowed", i)
		}
		rl.RecordFailure("1.2.3.4")
	}
	if rl.Allow("1.2.3.4") {
		t.Fatal("expected 4th attempt to be blocked")
	}
	rl.Reset("1.2.3.4")
	if !rl.Allow("1.2.3.4") {
		t.Fatal("expected reset to allow attempts again")
	}

	u := &models.User{ID: "u2", Username: "bob", Role: models.RoleUser, TokenVersion: 4}
	tok, err := GenerateToken([]byte("0123456789abcdef0123456789abcdef"), u)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ParseToken([]byte("0123456789abcdef0123456789abcdef"), tok)
	if err != nil || claims.TokenVersion != 4 {
		t.Fatalf("expected TokenVersion 4, got %+v (err=%v)", claims, err)
	}
}

func TestTOTPAndRecoveryCodes(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	uri := BuildTOTPURI("Gaksch Outpost", "admin", secret)
	if uri == "" || secret == "" {
		t.Fatal("expected non-empty TOTP secret and URI")
	}

	now := time.Unix(1700000000, 0).UTC()
	code, err := ComputeTOTP(secret, now)
	if err != nil {
		t.Fatalf("ComputeTOTP: %v", err)
	}
	if _, ok := VerifyTOTP(secret, code, now); !ok {
		t.Fatal("expected exact TOTP code to verify")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(25*time.Second)); !ok {
		t.Fatal("expected TOTP code to verify within +/- 1 step")
	}
	if _, ok := VerifyTOTP(secret, "000000", now); ok && code != "000000" {
		t.Fatal("expected invalid TOTP code to fail")
	}

	hmacSecret := []byte("0123456789abcdef0123456789abcdef")
	plain, hashed, err := GenerateRecoveryCodes(8, hmacSecret)
	if err != nil || len(plain) != 8 || len(hashed) != 8 {
		t.Fatalf("GenerateRecoveryCodes failed: len=%d/%d err=%v", len(plain), len(hashed), err)
	}
	rem, ok := ConsumeRecoveryCode(hashed, plain[0], hmacSecret)
	if !ok || len(rem) != 7 {
		t.Fatalf("expected recovery code consumption, ok=%v len=%d", ok, len(rem))
	}
	_, okAgain := ConsumeRecoveryCode(rem, plain[0], hmacSecret)
	if okAgain {
		t.Fatal("expected consumed recovery code to be rejected on reuse")
	}
}

func TestAPIKeysAndScopes(t *testing.T) {
	raw, prefix, hash, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	if len(raw) < 40 || prefix != raw[:12] || hash != HashAPIKey(raw) {
		t.Fatalf("unexpected api key fields: prefix=%s hash=%s", prefix, hash)
	}

	nonAdmin := SanitizeAPIScopes([]string{"admin", "write"}, false)
	if HasScope(nonAdmin, ScopeAdmin) || !HasScope(nonAdmin, ScopeWrite) || !HasScope(nonAdmin, ScopeRead) {
		t.Fatalf("unexpected non-admin scopes: %v", nonAdmin)
	}
	adminScopes := SanitizeAPIScopes([]string{"admin"}, true)
	if !HasScope(adminScopes, ScopeAdmin) || !HasScope(adminScopes, ScopeWrite) {
		t.Fatalf("unexpected admin scopes: %v", adminScopes)
	}
}

func TestSecretEncryptionAtRest(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	enc, err := EncryptSecret(key, "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatalf("EncryptSecret: %v", err)
	}
	if enc == "JBSWY3DPEHPK3PXP" {
		t.Fatal("expected encrypted output to differ from plaintext")
	}
	dec, err := DecryptSecret(key, enc)
	if err != nil || dec != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("DecryptSecret failed: dec=%q err=%v", dec, err)
	}
	legacy, err := DecryptSecret(key, "legacy-plaintext-secret")
	if err != nil || legacy != "legacy-plaintext-secret" {
		t.Fatalf("expected legacy plaintext passthrough, got %q err=%v", legacy, err)
	}
}

func TestRateLimiterKeepsCountingWhenFull(t *testing.T) {
	rl := NewRateLimiter(2, time.Minute)
	for i := 0; i < maxRateLimitKeys; i++ {
		rl.RecordFailure(fmt.Sprintf("ip:filler-%d", i))
	}
	for i := 0; i < 2; i++ {
		rl.RecordFailure("acct:victim")
	}
	if rl.Allow("acct:victim") {
		t.Fatal("a full limiter must still block a key that reached its limit")
	}
	if len(rl.records) > maxRateLimitKeys {
		t.Fatalf("limiter grew past its cap: %d", len(rl.records))
	}
}

func TestSecretEncryptionUsesSeparateKeyAndReadsV1(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	enc, err := EncryptSecret(key, "s3-secret")
	if err != nil || !strings.HasPrefix(enc, encPrefixV2) {
		t.Fatalf("expected v2 ciphertext, got %q (err=%v)", enc, err)
	}
	// Build a v1 value the way earlier releases did, with SHA-256(key).
	gcm, err := newGCM(deriveSecretKeyV1(key))
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	v1 := encPrefixV1 + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte("old-secret"), nil))
	if dec, err := DecryptSecret(key, v1); err != nil || dec != "old-secret" {
		t.Fatalf("v1 value no longer decrypts: %q %v", dec, err)
	}
	if bytes.Equal(deriveSecretKeyV1(key), deriveSecretKeyV2(key)) {
		t.Fatal("v2 key must differ from v1")
	}
}
