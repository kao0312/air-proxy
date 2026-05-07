package proxy

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const expectedJWTIssuer = "https://auth.jetbrains.ai"

// jwtPayload captures only the fields we look at.
type jwtPayload struct {
	Iss string `json:"iss"`
	Exp int64  `json:"exp"`
}

// fingerprint returns hex(sha256(token)). Used as cache key + log identifier.
func fingerprint(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func shortFP(fp string) string {
	if len(fp) > 8 {
		return fp[:8]
	}
	return fp
}

// parseJWTPayload returns the parsed payload of a Grazie JWT.
// We do NOT verify the signature (upstream does that).
func parseJWTPayload(token string) (*jwtPayload, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed JWT: expected 3 segments, got %d", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// Some signers pad — fall back to standard URL encoding.
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("base64 decode payload: %w", err)
		}
	}
	var p jwtPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("json decode payload: %w", err)
	}
	return &p, nil
}
