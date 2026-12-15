package ssh

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A hashed known_hosts entry must match a host name written in any case,
// as a plain entry does, so that a wrong key is a mismatch, not unknown (#229).
func TestHashedKnownHostsCase(t *testing.T) {
	good, _, _ := ed25519.GenerateKey(rand.Reader)
	evil, _, _ := ed25519.GenerateKey(rand.Reader)
	gk, _ := NewPublicKey(good)
	ek, _ := NewPublicKey(evil)
	salt := []byte("0123456789abcdefghij")
	hashed := func(host string) string {
		m := hmac.New(sha1.New, salt)
		m.Write([]byte(host))
		return "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(m.Sum(nil))
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	hf := filepath.Join(dir, "hashed")
	if err := os.WriteFile(plain, []byte(KnownHostsLine("example.com", 22, gk)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := hashed("example.com") + " " + MarshalAuthorizedKey(gk) + "\n" +
		hashed("[example.org]:2222") + " " + MarshalAuthorizedKey(gk) + "\n"
	if err := os.WriteFile(hf, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	pk, err := LoadKnownHosts(plain)
	if err != nil {
		t.Fatal(err)
	}
	hk, err := LoadKnownHosts(hf)
	if err != nil {
		t.Fatal(err)
	}
	var mm *KeyMismatchError
	if err := pk.Check("Example.COM", 22, ek); !errors.As(err, &mm) {
		t.Fatalf("plain: %v", err)
	}
	for _, tc := range []struct {
		host string
		port int
	}{{"Example.COM", 22}, {"example.com", 22}, {"EXAMPLE.org", 2222}} {
		if err := hk.Check(tc.host, tc.port, ek); !errors.As(err, &mm) {
			t.Errorf("hashed %s:%d, wrong key: got %v (%T), want *KeyMismatchError", tc.host, tc.port, err, err)
		}
		if err := hk.Check(tc.host, tc.port, gk); err != nil {
			t.Errorf("hashed %s:%d, right key: %v", tc.host, tc.port, err)
		}
		if n := len(hk.Keys(tc.host, tc.port)); n != 1 {
			t.Errorf("Keys(%s, %d) = %d keys, want 1", tc.host, tc.port, n)
		}
	}
}
