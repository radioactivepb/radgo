package minisign

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	k, err := GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("release manifest")
	sig, err := Sign(k, msg, "version 1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	pub := k.Public()
	c, err := pub.Verify(msg, sig)
	if err != nil || c != "version 1.2.0" {
		t.Fatalf("Verify: %q %v", c, err)
	}
	if _, err := pub.Verify([]byte("release manifesT"), sig); err != ErrSignature {
		t.Fatalf("tampered message: %v", err)
	}
	tampered := bytes.Replace(sig, []byte("version 1.2.0"), []byte("version 9.9.9"), 1)
	if _, err := pub.Verify(msg, tampered); err != ErrSignature {
		t.Fatalf("tampered comment: %v", err)
	}
	other, _ := GenerateKey(nil)
	if _, err := other.Public().Verify(msg, sig); err != ErrKeyID {
		t.Fatalf("other key: %v", err)
	}
	// key files round trip
	p2, err := ParsePublicKey(string(pub.Marshal()))
	if err != nil || p2.String() != pub.String() || p2.ID != pub.ID {
		t.Fatalf("public key round trip: %v", err)
	}
	if p3, err := ParsePublicKey(pub.String()); err != nil || !p3.Key.Equal(pub.Key) {
		t.Fatal("bare public key")
	}
	skf, _ := k.Marshal(nil)
	k2, err := ParsePrivateKey(skf, nil)
	if err != nil || !k2.Key.Equal(k.Key) || k2.ID != k.ID {
		t.Fatalf("secret key round trip: %v", err)
	}
	if _, err := Sign(k, msg, "two\nlines"); err == nil {
		t.Fatal("multi-line comment accepted")
	}
	if s, _ := Sign(k, msg, ""); !strings.Contains(string(s), "trusted comment: timestamp:") {
		t.Fatal("default trusted comment")
	}
}

func TestPickParams(t *testing.T) {
	// minisign's defaults give N = 2^20, r = 8, p = 1.
	if n, r, p := pickParams(defaultOps, defaultMem); n != 20 || r != 8 || p != 1 {
		t.Fatalf("got %d %d %d", n, r, p)
	}
}

func run(t *testing.T, stdin string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// TestCLI checks interoperability with the minisign command.
func TestCLI(t *testing.T) {
	ms, err := exec.LookPath("minisign")
	if err != nil {
		t.Skip("minisign not installed")
	}
	dir := t.TempDir()
	f := func(n string) string { return filepath.Join(dir, n) }
	msg := bytes.Repeat([]byte("payload "), 10000)
	os.WriteFile(f("msg"), msg, 0o644)

	// CLI key, CLI signatures (prehashed and legacy) -> our Verify.
	run(t, "", ms, "-G", "-W", "-p", f("pk"), "-s", f("sk"))
	pkb, _ := os.ReadFile(f("pk"))
	// Newer minisign builds can default to post-quantum (SLH-DSA) keys,
	// which this package doesn't support: the key's algorithm tag must be "Ed".
	if lines := strings.Split(strings.TrimSpace(string(pkb)), "\n"); len(lines) > 0 {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[len(lines)-1])); err == nil && len(raw) >= 2 && string(raw[:2]) != "Ed" {
			t.Skipf("minisign CLI made a %q key, not Ed25519", raw[:2])
		}
	}
	run(t, "", ms, "-S", "-s", f("sk"), "-m", f("msg"), "-t", "from the cli")
	run(t, "", ms, "-S", "-l", "-s", f("sk"), "-m", f("msg"), "-x", f("legacy.sig"))
	pub, err := ParsePublicKey(string(pkb))
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := os.ReadFile(f("msg.minisig"))
	if c, err := pub.Verify(msg, sig); err != nil || c != "from the cli" {
		t.Fatalf("CLI prehashed signature: %q %v", c, err)
	}
	if s, _ := ParseSignature(sig); !s.Prehashed {
		t.Fatal("expected prehashed")
	}
	leg, _ := os.ReadFile(f("legacy.sig"))
	if _, err := pub.VerifyReader(bytes.NewReader(msg), leg); err != nil {
		t.Fatalf("CLI legacy signature: %v", err)
	}
	// CLI unencrypted secret key -> our Sign -> CLI verify.
	skb, _ := os.ReadFile(f("sk"))
	priv, err := ParsePrivateKey(skb, nil)
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := Sign(priv, msg, "from radlib")
	os.WriteFile(f("msg.minisig"), ours, 0o644)
	run(t, "", ms, "-V", "-p", f("pk"), "-m", f("msg"))

	// Our key files -> CLI.
	k, _ := GenerateKey(nil)
	os.WriteFile(f("pk2"), k.Public().Marshal(), 0o644)
	sk2, _ := k.Marshal(nil)
	os.WriteFile(f("sk2"), sk2, 0o600)
	run(t, "", ms, "-S", "-s", f("sk2"), "-m", f("msg"), "-x", f("2.sig"))
	run(t, "", ms, "-V", "-p", f("pk2"), "-m", f("msg"), "-x", f("2.sig"))

	if testing.Short() {
		return
	}
	// Encrypted keys both ways (scrypt with 1 GiB each).
	run(t, "pw\npw\n", ms, "-G", "-p", f("pk3"), "-s", f("sk3"))
	sk3, _ := os.ReadFile(f("sk3"))
	if _, err := ParsePrivateKey(sk3, []byte("wrong")); err != ErrPassword {
		t.Fatalf("wrong password: %v", err)
	}
	p3, err := ParsePrivateKey(sk3, []byte("pw"))
	if err != nil {
		t.Fatalf("CLI encrypted key: %v", err)
	}
	pk3, _ := os.ReadFile(f("pk3"))
	if pp, _ := ParsePublicKey(string(pk3)); pp == nil || !pp.Key.Equal(p3.Public().Key) {
		t.Fatal("decrypted key does not match public key")
	}
	enc, err := k.Marshal([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f("sk4"), enc, 0o600)
	run(t, "secret\n", ms, "-S", "-s", f("sk4"), "-m", f("msg"), "-x", f("4.sig"))
	run(t, "", ms, "-V", "-p", f("pk2"), "-m", f("msg"), "-x", f("4.sig"))
}

func FuzzParse(f *testing.F) {
	k, _ := GenerateKey(nil)
	s, _ := Sign(k, []byte("x"), "c")
	f.Add(s)
	f.Add(k.Public().Marshal())
	f.Fuzz(func(t *testing.T, b []byte) {
		if sig, err := ParseSignature(b); err == nil {
			if _, err := ParseSignature(sig.Marshal()); err != nil {
				t.Fatal("re-parse failed")
			}
		}
		ParsePublicKey(string(b))
		ParsePrivateKey(b, nil)
	})
}

// TestPrivateKeyPublicHalf checks that a secret key whose stored public
// half does not belong to its seed is refused. Signing with a wrong
// public half makes signatures nobody can verify, and two signatures of
// one message under different public halves give away the secret key.
// An unencrypted key with a zero checksum (minisign -W) is not otherwise
// checked.
func TestPrivateKeyPublicHalf(t *testing.T) {
	k, _ := GenerateKey(nil)
	other, _ := GenerateKey(nil)
	skf, _ := k.Marshal(nil)
	b, err := base64.StdEncoding.DecodeString(strings.Split(string(skf), "\n")[1])
	if err != nil {
		t.Fatal(err)
	}
	copy(b[54+8+32:], other.Key[32:]) // the public half
	clear(b[54+72:])                  // minisign -W's zero checksum
	bad := "untrusted comment: x\n" + base64.StdEncoding.EncodeToString(b) + "\n"
	if _, err := ParsePrivateKey([]byte(bad), nil); err == nil {
		t.Fatal("key with a foreign public half accepted")
	}
	copy(b[54+8+32:], k.Key[32:])
	good := "untrusted comment: x\n" + base64.StdEncoding.EncodeToString(b) + "\n"
	if k2, err := ParsePrivateKey([]byte(good), nil); err != nil || !k2.Key.Equal(k.Key) {
		t.Fatalf("zero-checksum key: %v", err)
	}
}
