package ssh

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestHostKeyCallback(t *testing.T) {
	good := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	bad := ed25519.NewKeyFromSeed(append(make([]byte, ed25519.SeedSize-1), 1))
	gk, _ := NewPublicKey(good.Public())
	bk, _ := NewPublicKey(bad.Public())
	f := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(f, []byte(KnownHostsLine("example.org", 22, gk)+"\n"+KnownHostsLine("example.org", 2222, bk)+"\n"), 0o600)
	k, err := LoadKnownHosts(f)
	if err != nil {
		t.Fatal(err)
	}
	cb := k.HostKeyCallback()
	for _, c := range []struct {
		addr string
		key  PublicKey
		ok   bool
	}{
		{"example.org:22", gk, true},
		{"example.org", gk, true},
		{"example.org:22", bk, false},
		{"example.org:2222", bk, true},
		{"example.org:2222", gk, false},
		{"other.org:22", gk, false},
	} {
		if err := cb(c.addr, nil, c.key); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.addr, err)
		}
	}
}
