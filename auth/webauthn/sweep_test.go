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

// A cross-origin ceremony the RelyingParty does not allow wraps ErrOrigin
// too (#97 comment 4238, nit 4).
func TestCrossOriginErrOrigin(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	s := &Session{Challenge: make([]byte, 16), Ceremony: "get", Expires: time.Now().Add(time.Minute)}
	for _, extra := range []map[string]any{
		{"crossOrigin": true},
		{"topOrigin": "https://top.example"},
	} {
		m := map[string]any{"type": "webauthn.get", "challenge": base64.RawURLEncoding.EncodeToString(s.Challenge), "origin": "https://example.com"}
		for k, v := range extra {
			m[k] = v
		}
		b, _ := json.Marshal(m)
		if err := rp.checkClientData(s, b, "get"); !errors.Is(err, ErrOrigin) {
			t.Errorf("%v without AllowCrossOrigin: %v, want ErrOrigin", extra, err)
		}
	}
}
