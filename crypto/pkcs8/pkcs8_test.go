package pkcs8

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOpenSSL decrypts keys produced by the openssl command, when present.
func TestOpenSSL(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not installed")
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "k.pem")
	if out, err := exec.Command("openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256", "-out", plain).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, args := range [][]string{
		{"pkcs8", "-topk8", "-v2", "aes-256-cbc", "-v2prf", "hmacWithSHA256"},
		{"pkcs8", "-topk8", "-v2", "aes-128-cbc"},
		{"pkcs8", "-topk8", "-v2", "des3"},
		{"ec", "-aes256"},
		{"ec", "-des3"},
	} {
		enc := filepath.Join(dir, "e.pem")
		cmd := append(append([]string{}, args...), "-in", plain, "-out", enc, "-passout", "pass:s3cret")
		if out, err := exec.Command("openssl", cmd...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		data, _ := os.ReadFile(enc)
		b, _ := pem.Decode(data)
		if !IsEncrypted(b) {
			t.Fatalf("%v: not detected as encrypted", args)
		}
		if w, err := DecryptPEM(b, []byte("wrong")); err == nil {
			// Legacy PEM has no integrity check; padding passes by chance
			// now and then, but the key must not parse.
			if _, perr := x509.ParseECPrivateKey(w.Bytes); perr == nil {
				t.Fatalf("%v: wrong password accepted", args)
			}
		}
		d, err := DecryptPEM(b, []byte("s3cret"))
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var perr error
		if d.Type == "PRIVATE KEY" {
			_, perr = x509.ParsePKCS8PrivateKey(d.Bytes)
		} else {
			_, perr = x509.ParseECPrivateKey(d.Bytes)
		}
		if perr != nil {
			t.Fatalf("%v: %v", args, perr)
		}
	}
}
