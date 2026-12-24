package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/model"
)

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// jwtSessionProof binds verified JWT claims to the stored digest and signing
// key so background device ownership checks do not need the original token.
func jwtSessionProof(s *model.UserToken, key []byte) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "rustdesk-api/session/v1:%d:%d:%s", s.UserId, s.JWTExpiresAt, s.TokenDigest)
	return hex.EncodeToString(mac.Sum(nil))
}

func setSessionToken(s *model.UserToken, token string, signer *jwt.Jwt) {
	if token == "" {
		return
	}
	s.TokenDigest = tokenDigest(token)
	s.LegacyToken = len(token) == 32
	if strings.Count(token, ".") != 2 {
		return
	}
	// A JWT that cannot be verified under the configured key stays inactive.
	s.JWTExpiresAt = -1
	if signer == nil || len(signer.Key) == 0 {
		return
	}
	id, expiry, err := signer.ParseSession(token)
	if err == nil && id == s.UserId {
		s.JWTExpiresAt = expiry
		s.JWTProof = jwtSessionProof(s, signer.Key)
		s.ExpiredAt = min(s.ExpiredAt, expiry)
	}
}

func (store *sessionStore) activeSession(s *model.UserToken, now int64) bool {
	if s.TokenDigest == "" || s.ExpiredAt < now {
		return false
	}
	jwtEnabled := store.signer != nil && len(store.signer.Key) > 0
	if s.JWTExpiresAt == 0 {
		return !jwtEnabled
	}
	return jwtEnabled && s.JWTExpiresAt > now &&
		hmac.Equal([]byte(s.JWTProof), []byte(jwtSessionProof(s, store.signer.Key)))
}
