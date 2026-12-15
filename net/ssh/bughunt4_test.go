package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestB4KnownHostsLongLineDropsRevoked: a line over 1 MiB must not silently
// end the file and drop the @revoked line after it (#317).
func TestB4KnownHostsLongLineDropsRevoked(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, err := NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	long := "# " + strings.Repeat("x", 2<<20) + "\n"
	data := long + "@revoked * " + MarshalAuthorizedKey(key) + "\n"
	f := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(f, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	kh, err := LoadKnownHosts(f)
	if err != nil {
		return // fail closed
	}
	if err := kh.Check("example.com", 22, key); !errors.Is(err, ErrKeyRevoked) {
		t.Errorf("LoadKnownHosts returned nil error but dropped the @revoked line after a long line; Check = %v, want ErrKeyRevoked", err)
	}
}
