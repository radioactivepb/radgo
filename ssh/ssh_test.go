package ssh

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Vectors from the OpenBSD reference implementation of bcrypt_pbkdf.
func TestBcryptPBKDF(t *testing.T) {
	for _, v := range []struct {
		rounds              int
		pass, salt, wantHex string
	}{
		{12, "password", "salt", "1ae42c05d487bc02f64921a4ebe4ea93bcacfe135fda99974c06b7b01fae149a"},
		{3, "passwordy\x00PASSWORD\x00", "salty\x00SALT\x00", "7f310bd3e78c3280c59ce4595211a2928e8d4ec744c1ed2efc9f764e3388e0ad"},
	} {
		got := bcryptPBKDF([]byte(v.pass), []byte(v.salt), v.rounds, 32)
		if hexs(got) != v.wantHex {
			t.Errorf("rounds %d: %x", v.rounds, got)
		}
	}
}

func hexs(b []byte) string {
	const h = "0123456789abcdef"
	var s strings.Builder
	for _, c := range b {
		s.WriteByte(h[c>>4])
		s.WriteByte(h[c&15])
	}
	return s.String()
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParsePrivateKeys(t *testing.T) {
	for _, c := range []struct {
		file, pass, typ string
	}{
		{"client_ed25519", "", "ssh-ed25519"},
		{"client_enc", "hunter2", "ssh-ed25519"},
		{"rsa.pem", "", "ssh-rsa"},
		{"rsa_pk8_enc.pem", "hunter2", "ssh-rsa"},
		{"ec384.pem", "", "ecdsa-sha2-nistp384"},
	} {
		s, err := ParsePrivateKey(readFile(t, c.file), []byte(c.pass))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if s.PublicKey().Type() != c.typ {
			t.Errorf("%s: type %s", c.file, s.PublicKey().Type())
		}
		data := []byte("session data")
		sig, err := s.Sign(data, "")
		if err != nil {
			t.Errorf("%s: sign: %v", c.file, err)
			continue
		}
		if err := s.PublicKey().Verify(data, sig); err != nil {
			t.Errorf("%s: verify: %v", c.file, err)
		}
		if err := s.PublicKey().Verify([]byte("other"), sig); err == nil {
			t.Errorf("%s: verified the wrong data", c.file)
		}
		if strings.HasPrefix(c.file, "client") {
			pub, err := ParseAuthorizedKey(string(readFile(t, c.file+".pub")))
			if err != nil || !bytes.Equal(pub.Marshal(), s.PublicKey().Marshal()) {
				t.Errorf("%s: .pub does not match: %v", c.file, err)
			}
		}
	}
	if _, err := ParsePrivateKey(readFile(t, "client_enc"), nil); !errors.Is(err, ErrPassphraseRequired) {
		t.Errorf("no passphrase: %v", err)
	}
	if _, err := ParsePrivateKey(readFile(t, "client_enc"), []byte("wrong")); !errors.Is(err, ErrBadPassphrase) {
		t.Errorf("wrong passphrase: %v", err)
	}
}

func TestRSASHA2Signatures(t *testing.T) {
	s, err := ParsePrivateKey(readFile(t, "rsa.pem"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, algo := range []string{"rsa-sha2-256", "rsa-sha2-512", "ssh-rsa"} {
		sig, err := s.Sign([]byte("x"), algo)
		if err != nil {
			t.Fatalf("%s: %v", algo, err)
		}
		if !strings.Contains(string(sig), algo) {
			t.Errorf("%s: blob names a different algorithm", algo)
		}
		if err := s.PublicKey().Verify([]byte("x"), sig); err != nil {
			t.Errorf("%s: %v", algo, err)
		}
	}
}

func TestKnownHosts(t *testing.T) {
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	ed, _ := NewSigner(edPriv)
	ecPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ec, _ := NewSigner(ecPriv)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := NewSigner(otherPriv)

	// a hashed entry for [hashed.example]:2222
	salt := []byte("0123456789abcdefghij")
	m := hmac.New(sha1.New, salt)
	m.Write([]byte("[hashed.example]:2222"))
	hashed := "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(m.Sum(nil))

	file := filepath.Join(t.TempDir(), "known_hosts")
	lines := []string{
		"# comment",
		"plain.example,10.0.0.1 " + MarshalAuthorizedKey(ed.PublicKey()),
		hashed + " " + MarshalAuthorizedKey(ec.PublicKey()),
		"*.wild.example,!bad.wild.example " + MarshalAuthorizedKey(ed.PublicKey()),
		"@revoked revoked.example " + MarshalAuthorizedKey(other.PublicKey()),
	}
	os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	kh, err := LoadKnownHosts(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		host string
		port int
		key  PublicKey
		want string // "", "unknown", "mismatch", "revoked"
	}{
		{"plain.example", 22, ed.PublicKey(), ""},
		{"10.0.0.1", 22, ed.PublicKey(), ""},
		{"plain.example", 2200, ed.PublicKey(), "unknown"},
		{"plain.example", 22, other.PublicKey(), "mismatch"},
		{"hashed.example", 2222, ec.PublicKey(), ""},
		{"hashed.example", 22, ec.PublicKey(), "unknown"},
		{"a.wild.example", 22, ed.PublicKey(), ""},
		{"bad.wild.example", 22, ed.PublicKey(), "unknown"},
		{"revoked.example", 22, other.PublicKey(), "revoked"},
	} {
		err := kh.Check(c.host, c.port, c.key)
		var got string
		var ku *KeyUnknownError
		var km *KeyMismatchError
		switch {
		case err == nil:
		case errors.As(err, &ku):
			got = "unknown"
		case errors.As(err, &km):
			got = "mismatch"
		case errors.Is(err, ErrKeyRevoked):
			got = "revoked"
		default:
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s:%d: got %q want %q", c.host, c.port, got, c.want)
		}
	}
	if algs := kh.Algorithms("hashed.example", 2222); len(algs) == 0 || algs[0] != "ecdsa-sha2-nistp256" {
		t.Errorf("algorithms: %v", algs)
	}
}

func TestWildMatch(t *testing.T) {
	for _, c := range []struct {
		p, s string
		ok   bool
	}{
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "example.com", false},
		{"host?", "host1", true},
		{"[host]:22*", "[host]:2222", true},
		{"[10.0.0.?]:22", "[10.0.0.5]:22", true},
	} {
		if wildMatch(c.p, c.s) != c.ok {
			t.Errorf("%q %q", c.p, c.s)
		}
	}
}
