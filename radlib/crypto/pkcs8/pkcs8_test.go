package pkcs8

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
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
	// prime256v1 is OpenSSL's own name for P-256 and the one every
	// version and LibreSSL know; the NIST name "P-256" is refused by old
	// ones ("parameter setting error ... invalid curve", seen with the
	// openssl of Git for Windows in the 0.2.0 smoke run).
	var genErr []byte
	for _, curve := range []string{"prime256v1", "P-256"} {
		out, err := exec.Command("openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:"+curve, "-out", plain).CombinedOutput()
		if err == nil {
			genErr = nil
			break
		}
		genErr = append(genErr, fmt.Sprintf("%s: %v %s\n", curve, err, out)...)
	}
	if genErr != nil {
		if opensslTooOld(genErr) {
			t.Skipf("the installed openssl cannot make a P-256 key:\n%s", genErr)
		}
		t.Fatalf("%s", genErr)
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
			if opensslTooOld(out) {
				t.Logf("%v: skipped, the installed openssl does not support it: %v %s", args, err, out)
				continue
			}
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

// opensslTooOld reports whether openssl's output says it does not know a
// curve, cipher or option it was given: an old OpenSSL or LibreSSL, as
// Git for Windows puts on PATH.
func opensslTooOld(out []byte) bool {
	for _, s := range []string{"invalid curve", "unknown curve", "parameter setting error", "nknown option", "nrecognized", "nknown cipher", "nsupported"} {
		if bytes.Contains(out, []byte(s)) {
			return true
		}
	}
	return false
}
