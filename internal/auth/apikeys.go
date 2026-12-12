package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

const (
	ScopeRead  = "read"
	ScopeWrite = "write"
	ScopeAdmin = "admin"
)

func SanitizeAPIScopes(scopes []string, isAdmin bool) []string {
	hasRead := false
	hasWrite := false
	hasAdmin := false
	for _, s := range scopes {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case ScopeRead:
			hasRead = true
		case ScopeWrite:
			hasWrite = true
		case ScopeAdmin:
			if isAdmin {
				hasAdmin = true
			}
		}
	}
	var out []string
	if hasRead || hasWrite || hasAdmin || len(scopes) == 0 {
		out = append(out, ScopeRead)
	}
	if hasWrite || hasAdmin {
		if !slices.Contains(out, ScopeWrite) {
			out = append(out, ScopeWrite)
		}
	}
	if hasAdmin {
		out = append(out, ScopeAdmin)
	}
	return out
}

func HasScope(scopes []string, required string) bool {
	if slices.Contains(scopes, ScopeAdmin) {
		return true
	}
	if required == ScopeRead && slices.Contains(scopes, ScopeWrite) {
		return true
	}
	return slices.Contains(scopes, required)
}

func GenerateAPIKey() (rawToken, prefix, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	rawToken = "opk_" + hex.EncodeToString(buf)
	prefix = rawToken[:12]
	hash = HashAPIKey(rawToken)
	return rawToken, prefix, hash, nil
}

func HashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}
