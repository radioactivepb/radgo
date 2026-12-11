package webauthn

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// A challenge or origin mismatch wraps ErrChallenge or ErrOrigin, so a
// server can tell them from other failures.
func TestClientDataErrors(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	s := &Session{Challenge: make([]byte, 16), Ceremony: "get", Expires: time.Now().Add(time.Minute)}
	cd := func(challenge []byte, origin string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": origin})
		return b
	}
	if err := rp.checkClientData(s, cd(s.Challenge, "https://example.com"), "get"); err != nil {
		t.Fatalf("good client data: %v", err)
	}
	other := make([]byte, 16)
	other[0] = 1
	if err := rp.checkClientData(s, cd(other, "https://example.com"), "get"); !errors.Is(err, ErrChallenge) {
		t.Errorf("wrong challenge: %v, want ErrChallenge", err)
	}
	if err := rp.checkClientData(s, cd(s.Challenge, "https://evil.example"), "get"); !errors.Is(err, ErrOrigin) {
		t.Errorf("wrong origin: %v, want ErrOrigin", err)
	}
}
