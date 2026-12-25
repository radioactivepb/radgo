package ssh

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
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

// A host with a recorded key that presents a key of another type is a
// mismatch, not an unknown host.
func TestCheckOtherKeyType(t *testing.T) {
	newEd := func() PublicKey {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		k, _ := NewPublicKey(pub)
		return k
	}
	newEC := func(c elliptic.Curve) PublicKey {
		priv, err := ecdsa.GenerateKey(c, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		k, _ := NewPublicKey(&priv.PublicKey)
		return k
	}
	ed, ed2, ec, ec2, ec384 := newEd(), newEd(), newEC(elliptic.P256()), newEC(elliptic.P256()), newEC(elliptic.P384())
	f := filepath.Join(t.TempDir(), "known_hosts")
	lines := KnownHostsLine("one.example", 22, ed) + "\n" +
		KnownHostsLine("two.example", 22, ed) + "\n" +
		KnownHostsLine("two.example", 22, ec) + "\n" +
		"@cert-authority ca.example " + MarshalAuthorizedKey(ed) + "\n" +
		"@revoked * " + MarshalAuthorizedKey(ec384) + "\n"
	if err := os.WriteFile(f, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err := LoadKnownHosts(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, host string
		key        PublicKey
		line       int // of the KeyMismatchError; 0 for no error, -1 unknown, -2 revoked
	}{
		{"recorded", "one.example", ed, 0},
		{"other key, same type", "one.example", ed2, 1},
		{"other type", "one.example", ec, 1},
		{"second recorded type", "two.example", ec, 0},
		{"two types, wrong first", "two.example", ed2, 2},
		{"two types, wrong second", "two.example", ec2, 3},
		{"no key", "new.example", ec, -1},
		{"only a CA key", "ca.example", ec, -1}, // host certificates are not supported
		{"revoked, other type", "one.example", ec384, -2},
	} {
		err := k.Check(c.host, 22, c.key)
		var mm *KeyMismatchError
		var ku *KeyUnknownError
		ok := false
		switch c.line {
		case 0:
			ok = err == nil
		case -1:
			ok = errors.As(err, &ku)
		case -2:
			ok = errors.Is(err, ErrKeyRevoked)
		default:
			ok = errors.As(err, &mm) && mm.Line == c.line
		}
		if !ok {
			t.Errorf("%s: got %T %v", c.name, err, err)
		}
	}
}
