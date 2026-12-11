package ssh

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"
)

// TestPublicKeyKnownVector checks the wire format (RFC 8709 section 4: the
// string "ssh-ed25519" and the 32 key bytes) and both fingerprints of
// testdata/client_ed25519.pub. The expected values were computed with
// Python's hashlib over the base64-decoded key blob, not with this package.
func TestPublicKeyKnownVector(t *testing.T) {
	line := strings.TrimSpace(string(readFile(t, "client_ed25519.pub")))
	k, err := ParseAuthorizedKey(line)
	if err != nil {
		t.Fatal(err)
	}
	const wantBlob = "0000000b7373682d6564323535313900000020addd325c5fbe8da562a82e6443340b2e0a6d7cb7dd98acd064e03b89e5517bf7"
	if got := hex.EncodeToString(k.Marshal()); got != wantBlob {
		t.Errorf("Marshal = %s, want %s", got, wantBlob)
	}
	if got, want := FingerprintSHA256(k), "n1NSY1VrbsQ9hlZfcuTnMGTnIZM/9gbUxJVmr+wKw2o"; got != want {
		t.Errorf("FingerprintSHA256 = %q, want %q", got, want)
	}
	if got, want := FingerprintMD5(k), "4662ac8a98b6e7f856a865c6cad1f74c"; got != want {
		t.Errorf("FingerprintMD5 = %q, want %q", got, want)
	}
	if got := MarshalAuthorizedKey(k); got != line {
		t.Errorf("MarshalAuthorizedKey = %q, want %q", got, line)
	}
}

func rsaKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// TestKeyRoundTrips marshals, parses, signs and verifies a key of every
// supported type and checks the signatures independently with the standard
// library.
func TestKeyRoundTrips(t *testing.T) {
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	rk := rsaKey(t, 2048)
	curves := []struct {
		c    elliptic.Curve
		name string
	}{{elliptic.P256(), "nistp256"}, {elliptic.P384(), "nistp384"}, {elliptic.P521(), "nistp521"}}

	type tc struct {
		name string
		priv crypto.Signer
		typ  string
		algo string // signature algorithm to ask for
		sigT string // signature type name inside the blob
		std  func(t *testing.T, data, sigBody []byte) bool
	}
	tests := []tc{
		{"ed25519", edPriv, "ssh-ed25519", "", "ssh-ed25519",
			func(t *testing.T, data, sig []byte) bool { return ed25519.Verify(edPub, data, sig) }},
		{"rsa default is sha2-256", rk, "ssh-rsa", "", "rsa-sha2-256",
			func(t *testing.T, data, sig []byte) bool {
				d := sha256.Sum256(data)
				return rsa.VerifyPKCS1v15(&rk.PublicKey, crypto.SHA256, d[:], sig) == nil
			}},
		{"rsa sha2-512", rk, "ssh-rsa", "rsa-sha2-512", "rsa-sha2-512",
			func(t *testing.T, data, sig []byte) bool {
				d := sha512.Sum512(data)
				return rsa.VerifyPKCS1v15(&rk.PublicKey, crypto.SHA512, d[:], sig) == nil
			}},
	}
	for _, c := range curves {
		pk, _ := ecdsa.GenerateKey(c.c, rand.Reader)
		var h crypto.Hash
		switch c.name {
		case "nistp256":
			h = crypto.SHA256
		case "nistp384":
			h = crypto.SHA384
		default:
			h = crypto.SHA512
		}
		tests = append(tests, tc{"ecdsa " + c.name, pk, "ecdsa-sha2-" + c.name, "", "ecdsa-sha2-" + c.name,
			func(t *testing.T, data, sig []byte) bool {
				// RFC 5656 section 3.1.2: the signature is two mpints r and s.
				r := &rd{b: sig}
				rr, ss := r.mpint(), r.mpint()
				if r.err != nil || len(r.b) != 0 {
					t.Errorf("signature body is not exactly two mpints: %v", r.err)
					return false
				}
				hh := h.New()
				hh.Write(data)
				return ecdsa.Verify(&pk.PublicKey, hh.Sum(nil), rr, ss)
			}})
	}

	data := []byte("the data to sign")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := NewSigner(tt.priv)
			if err != nil {
				t.Fatal(err)
			}
			pub := s.PublicKey()
			if pub.Type() != tt.typ {
				t.Fatalf("Type = %q, want %q", pub.Type(), tt.typ)
			}
			// Marshal then ParsePublicKey gives the same blob.
			back, err := ParsePublicKey(pub.Marshal())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(back.Marshal(), pub.Marshal()) || back.Type() != tt.typ {
				t.Error("key changed in a Marshal/Parse round trip")
			}
			// The same through an authorized_keys line.
			again, err := ParseAuthorizedKey(MarshalAuthorizedKey(pub) + " me@host")
			if err != nil || !bytes.Equal(again.Marshal(), pub.Marshal()) {
				t.Errorf("authorized key round trip: %v", err)
			}
			sig, err := s.Sign(data, tt.algo)
			if err != nil {
				t.Fatal(err)
			}
			r := &rd{b: sig}
			name, body := r.str(), r.bytes()
			if r.err != nil || len(r.b) != 0 || name != tt.sigT {
				t.Fatalf("signature blob: name %q (want %q), err %v, %d trailing bytes", name, tt.sigT, r.err, len(r.b))
			}
			if !tt.std(t, data, body) {
				t.Error("the standard library does not accept the signature")
			}
			if tt.std(t, []byte("other data"), body) {
				t.Error("the standard library accepted the signature for other data")
			}
			if err := back.Verify(data, sig); err != nil {
				t.Errorf("Verify: %v", err)
			}
			if err := back.Verify([]byte("other data"), sig); err == nil {
				t.Error("Verify accepted the wrong data")
			}
			// Flip a bit in the signature body: never verifies.
			bad := append([]byte(nil), sig...)
			bad[len(bad)-1] ^= 1
			if err := back.Verify(data, bad); err == nil {
				t.Error("Verify accepted a corrupted signature")
			}
			if err := back.Verify(data, sig[:len(sig)-3]); err == nil {
				t.Error("Verify accepted a truncated signature")
			}
		})
	}
}

func TestRSALegacyAndUnknownAlgorithms(t *testing.T) {
	rk := rsaKey(t, 2048)
	s, _ := NewSigner(rk)
	sig, err := s.Sign([]byte("x"), "ssh-rsa") // SHA-1, still needed by old servers
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PublicKey().Verify([]byte("x"), sig); err != nil {
		t.Errorf("ssh-rsa signature: %v", err)
	}
	if _, err := s.Sign([]byte("x"), "rsa-sha3-256"); err == nil {
		t.Error("Sign accepted an unsupported algorithm")
	}
	// A signature under a name the key does not support is refused.
	forged := buf(nil).str("rsa-sha3-256").bytes(make([]byte, 256))
	if err := s.PublicKey().Verify([]byte("x"), forged); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("Verify with an unknown algorithm: %v", err)
	}
	// Servers may drop leading zero bytes of the signature: Verify pads them.
	for i := 0; i < 200; i++ {
		sg, _ := s.Sign([]byte{byte(i)}, "rsa-sha2-256")
		r := &rd{b: sg}
		r.str()
		body := r.bytes()
		if body[0] != 0 {
			continue
		}
		trimmed := buf(nil).str("rsa-sha2-256").bytes(bytes.TrimLeft(body, "\x00"))
		if err := s.PublicKey().Verify([]byte{byte(i)}, trimmed); err != nil {
			t.Errorf("signature with stripped leading zeros: %v", err)
		}
		return
	}
	t.Log("no signature with a leading zero byte in 200 tries; stripped-zero case not exercised")
}

func TestParsePublicKeyRejects(t *testing.T) {
	ed := buf(nil).str("ssh-ed25519").bytes(make([]byte, 32))
	weakN := new(big.Int).Lsh(big.NewInt(1), 1000) // 1001 bits
	okN := new(big.Int).Lsh(big.NewInt(1), 1100)
	p256 := elliptic.P256()
	k, _ := ecdsa.GenerateKey(p256, rand.Reader)
	//lint:ignore SA1019 the point encoding is what SSH uses
	pt := elliptic.Marshal(p256, k.X, k.Y)
	badPt := append([]byte(nil), pt...)
	badPt[len(badPt)-1] ^= 1 // no longer on the curve

	tests := []struct {
		name string
		blob []byte
		ok   bool
	}{
		{"ed25519", ed, true},
		{"ed25519 short key", buf(nil).str("ssh-ed25519").bytes(make([]byte, 31)), false},
		{"ed25519 long key", buf(nil).str("ssh-ed25519").bytes(make([]byte, 33)), false},
		{"ed25519 no key", buf(nil).str("ssh-ed25519"), false},
		{"rsa 1101 bits", buf(nil).str("ssh-rsa").mpint(big.NewInt(65537)).mpint(okN), true},
		{"rsa under 1024 bits", buf(nil).str("ssh-rsa").mpint(big.NewInt(65537)).mpint(weakN), false},
		{"rsa exponent 1", buf(nil).str("ssh-rsa").mpint(big.NewInt(1)).mpint(okN), false},
		{"rsa exponent 2", buf(nil).str("ssh-rsa").mpint(big.NewInt(2)).mpint(okN), false},
		{"rsa exponent 3", buf(nil).str("ssh-rsa").mpint(big.NewInt(3)).mpint(okN), true},
		{"rsa exponent 2^31", buf(nil).str("ssh-rsa").mpint(big.NewInt(1 << 31)).mpint(okN), false},
		{"rsa exponent too big for int64", buf(nil).str("ssh-rsa").mpint(new(big.Int).Lsh(big.NewInt(1), 70)).mpint(okN), false},
		{"rsa truncated", buf(nil).str("ssh-rsa").mpint(big.NewInt(65537)), false},
		{"ecdsa p256", buf(nil).str("ecdsa-sha2-nistp256").str("nistp256").bytes(pt), true},
		{"ecdsa name and curve disagree", buf(nil).str("ecdsa-sha2-nistp384").str("nistp256").bytes(pt), false},
		{"ecdsa unknown curve", buf(nil).str("ecdsa-sha2-nistp256").str("secp256k1").bytes(pt), false},
		{"ecdsa point off the curve", buf(nil).str("ecdsa-sha2-nistp256").str("nistp256").bytes(badPt), false},
		{"ecdsa compressed point", buf(nil).str("ecdsa-sha2-nistp256").str("nistp256").bytes(append([]byte{2}, pt[1:33]...)), false},
		{"ecdsa empty point", buf(nil).str("ecdsa-sha2-nistp256").str("nistp256").bytes(nil), false},
		{"unknown type", buf(nil).str("ssh-dss").bytes([]byte{1}), false},
		{"empty", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePublicKey(tt.blob)
			if tt.ok {
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got.Marshal()[:4], tt.blob[:4]) {
					t.Errorf("type prefix changed")
				}
				return
			}
			if err == nil {
				t.Errorf("ParsePublicKey accepted %x as %s", tt.blob, got.Type())
			}
		})
	}
}

func TestAuthorizedKeyLines(t *testing.T) {
	good := strings.TrimSpace(string(readFile(t, "client_ed25519.pub")))
	fields := strings.Fields(good)
	tests := []struct {
		name string
		line string
		ok   bool
	}{
		{"plain", good, true},
		{"with comment", good + " user@host with spaces", true},
		{"extra whitespace", "  " + fields[0] + " \t " + fields[1] + "  ", true},
		{"missing key", fields[0], false},
		{"empty", "", false},
		{"not base64", fields[0] + " !!!!", false},
		{"type does not match blob is decided by the blob", "ssh-rsa " + fields[1], true},
		{"blob of another unsupported type", "ssh-dss " + base64.StdEncoding.EncodeToString(buf(nil).str("ssh-dss")), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k, err := ParseAuthorizedKey(tt.line)
			if (err == nil) != tt.ok {
				t.Fatalf("ParseAuthorizedKey(%q) = %v, %v; want success %v", tt.line, k, err, tt.ok)
			}
		})
	}
}

func TestNewPublicKeyTypes(t *testing.T) {
	if _, err := NewPublicKey("not a key"); err == nil {
		t.Error("NewPublicKey accepted a string")
	}
	if _, err := NewPublicKey(&ecdsa.PublicKey{Curve: elliptic.P224()}); err == nil {
		t.Error("NewPublicKey accepted a P-224 key")
	}
	ed, _, _ := ed25519.GenerateKey(rand.Reader)
	if k, err := NewPublicKey(ed); err != nil || k.Type() != "ssh-ed25519" {
		t.Errorf("ed25519: %v %v", k, err)
	}
}

// TestParseECDSADER checks the ASN.1 ECDSA-Sig-Value reader on hand-built
// encodings: short and long length forms, high-bit integers (which carry a
// leading zero), and malformed input.
func TestParseECDSADER(t *testing.T) {
	tests := []struct {
		name string
		der  string
		r, s int64
		ok   bool
	}{
		{"small", "3006020101020102", 1, 2, true},
		{"high bit has leading zero", "3008020200ff020200fe", 255, 254, true},
		{"long form length", "30810602010102" + "0102", 1, 2, true},
		{"two byte long form", "3082000602010102" + "0102", 1, 2, true},
		{"wrong outer tag", "3106020101020102", 0, 0, false},
		{"wrong integer tag", "3006040101020102", 0, 0, false},
		{"empty", "", 0, 0, false},
		{"one byte", "30", 0, 0, false},
		{"sequence longer than data", "3007020101020102", 0, 0, false},
		{"integer longer than sequence", "3005020101020102", 0, 0, false},
		{"missing second integer", "3003020101", 0, 0, false},
		{"indefinite length", "3080020101020102", 0, 0, false},
		{"three byte length form", "308300000602010102" + "0102", 0, 0, false},
		{"length form truncated", "3082", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			der, err := hex.DecodeString(tt.der)
			if err != nil {
				t.Fatal(err)
			}
			r, s, err := parseECDSADER(der)
			if !tt.ok {
				if err == nil {
					t.Fatalf("parseECDSADER(%s) = %v, %v; want an error", tt.der, r, s)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if r.Int64() != tt.r || s.Int64() != tt.s {
				t.Errorf("= %v, %v; want %d, %d", r, s, tt.r, tt.s)
			}
		})
	}
}
