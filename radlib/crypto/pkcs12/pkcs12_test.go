package pkcs12

import (
	"bytes"
	"crypto/cipher"
	"crypto/des"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestRC2Vectors(t *testing.T) {
	// RFC 2268 section 5
	cases := []struct {
		key  string
		bits int
		pt   string
		ct   string
	}{
		{"0000000000000000", 63, "0000000000000000", "ebb773f993278eff"},
		{"ffffffffffffffff", 64, "ffffffffffffffff", "278b27e42e2f0d49"},
		{"3000000000000000", 64, "1000000000000001", "30649edf9be7d2c2"},
		{"88", 64, "0000000000000000", "61a8a244adacccf0"},
		{"88bca90e90875a7f0f79c384627bafb2", 128, "0000000000000000", "2269552ab0f85ca6"},
	}
	for _, c := range cases {
		k, _ := hex.DecodeString(c.key)
		pt, _ := hex.DecodeString(c.pt)
		b := newRC2(k, c.bits)
		got := make([]byte, 8)
		b.Encrypt(got, pt)
		if hex.EncodeToString(got) != c.ct {
			t.Errorf("key %s: got %x want %s", c.key, got, c.ct)
		}
		back := make([]byte, 8)
		b.Decrypt(back, got)
		if !bytes.Equal(back, pt) {
			t.Errorf("key %s: decrypt mismatch", c.key)
		}
	}
}

func TestDecodeOpenSSL(t *testing.T) {
	for _, c := range []struct {
		file, pass string
		chain      int
	}{
		{"modern.p12", "s3cret", 1},
		{"legacy.p12", "s3cret", 0},
		{"des.p12", "s3cret", 0},
		{"empty.p12", "", 0},
	} {
		data, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		key, leaf, chain, err := DecodeChain(data, c.pass)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if key == nil || leaf == nil || len(chain) != c.chain {
			t.Errorf("%s: key %T leaf %v chain %d", c.file, key, leaf != nil, len(chain))
		}
		if c.chain == 0 {
			if k2, l2, err := Decode(data, c.pass); err != nil || k2 == nil || l2 == nil || !l2.Equal(leaf) {
				t.Errorf("%s: Decode: key %T leaf %v err %v", c.file, k2, l2 != nil, err)
			}
		} else if _, _, err := Decode(data, c.pass); !errors.Is(err, ErrExtraCertificates) {
			t.Errorf("%s: Decode of a file with a chain: got %v, want ErrExtraCertificates", c.file, err)
		}
		if c.pass != "" {
			if _, _, err := Decode(data, "wrong"); err != ErrIncorrectPassword {
				t.Errorf("%s: wrong password gave %v", c.file, err)
			}
			if _, _, _, err := DecodeChain(data, "wrong"); err != ErrIncorrectPassword {
				t.Errorf("%s: wrong password gave %v", c.file, err)
			}
		}
	}
}

// Decode refuses a file with CA certificates instead of dropping them;
// DecodeChain returns them. testdata/modern.p12 holds one CA certificate.
func TestDecodeExtraCertificates(t *testing.T) {
	data, err := os.ReadFile("testdata/modern.p12")
	if err != nil {
		t.Fatal(err)
	}
	key, cert, err := Decode(data, "s3cret")
	if !errors.Is(err, ErrExtraCertificates) {
		t.Fatalf("Decode: got %v, want ErrExtraCertificates", err)
	}
	if key != nil || cert != nil {
		t.Fatalf("Decode returned key %T cert %v with an error", key, cert != nil)
	}
	if want := "pkcs12: file holds 1 more certificate; use DecodeChain"; err.Error() != want {
		t.Errorf("Decode error %q, want %q", err, want)
	}
	key, cert, caCerts, err := DecodeChain(data, "s3cret")
	if err != nil {
		t.Fatalf("DecodeChain: %v", err)
	}
	if key == nil || cert == nil || len(caCerts) != 1 {
		t.Fatalf("DecodeChain: key %T cert %v caCerts %d", key, cert != nil, len(caCerts))
	}
	if got := (&extraCertsError{3}).Error(); got != "pkcs12: file holds 3 more certificates; use DecodeChain" {
		t.Errorf("plural message %q", got)
	}
}

// testdata/nomac.p12 has no MacData. Made with OpenSSL 3.0.13:
//
//	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
//	    -keyout k.pem -out c.pem -subj /CN=nomac -days 36500
//	openssl pkcs12 -export -nomac -inkey k.pem -in c.pem \
//	    -passout pass:s3cret -out nomac.p12
func TestDecodeNoMAC(t *testing.T) {
	data, err := os.ReadFile("testdata/nomac.p12")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decode(data, "s3cret"); err == nil {
		t.Fatal("Decode accepted a file with no MAC")
	} else if !errors.Is(err, ErrNoMAC) {
		t.Fatalf("Decode: got %v, want ErrNoMAC", err)
	}
	if _, _, _, err := DecodeChainWith(data, "s3cret", nil); !errors.Is(err, ErrNoMAC) {
		t.Fatalf("DecodeChainWith(nil): got %v, want ErrNoMAC", err)
	}
	key, leaf, chain, err := DecodeChainWith(data, "s3cret", &DecodeOptions{AllowNoMAC: true})
	if err != nil {
		t.Fatalf("AllowNoMAC: %v", err)
	}
	if key == nil || leaf == nil || len(chain) != 0 || leaf.Subject.CommonName != "nomac" {
		t.Fatalf("AllowNoMAC: key %T leaf %v chain %d", key, leaf, len(chain))
	}
	if _, _, _, err := DecodeChainWith(data, "wrong", &DecodeOptions{AllowNoMAC: true}); err != ErrIncorrectPassword {
		t.Fatalf("AllowNoMAC, wrong password: %v", err)
	}
}

func TestDecodeLimits(t *testing.T) {
	for _, c := range []struct {
		file, pass string
	}{
		{"modern.p12", "s3cret"},
		{"legacy.p12", "s3cret"},
		{"des.p12", "s3cret"},
		{"empty.p12", ""},
	} {
		data, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := DecodeChainWith(data, c.pass, &DecodeOptions{}); err != nil {
			t.Errorf("%s: zero options: %v", c.file, err)
		}
		for _, o := range []DecodeOptions{
			{MaxIterations: 100},
			{MaxTotalIterations: 3000},
			{MaxBags: 1},
		} {
			if _, _, _, err := DecodeChainWith(data, c.pass, &o); !errors.Is(err, ErrTooLarge) {
				t.Errorf("%s: %+v: got %v, want ErrTooLarge", c.file, o, err)
			}
		}
	}
}

// pfxBuilder makes PKCS#12 files for tests, with the package's own KDF.
type pfxBuilder struct {
	pass  string
	infos []contentInfo
}

func explicit(t testing.TB, v any) asn1.RawValue {
	t.Helper()
	b, err := asn1.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: b}
}

func pbe3DES(t testing.TB, plain []byte, pass string, iter int) (algID, []byte) {
	t.Helper()
	salt := []byte("saltsalt")
	params, err := asn1.Marshal(pbeParams{Salt: salt, Iterations: iter})
	if err != nil {
		t.Fatal(err)
	}
	alg := algID{Algorithm: oidPBEWithSHA3DES, Parameters: asn1.RawValue{FullBytes: params}}
	bmp := bmpPassword(pass)
	key := kdf(sha1.New, 64, 24, 1, salt, bmp, iter)
	iv := kdf(sha1.New, 64, 8, 2, salt, bmp, iter)
	block, err := des.NewTripleDESCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	pad := 8 - len(plain)%8
	data := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	return alg, data
}

func (pb *pfxBuilder) addData(t testing.TB, bags []safeBag) {
	t.Helper()
	contents, err := asn1.Marshal(bags)
	if err != nil {
		t.Fatal(err)
	}
	pb.infos = append(pb.infos, contentInfo{ContentType: oidData, Content: explicit(t, contents)})
}

// addEncrypted adds an encryptedData content whose payload is never valid;
// tests use it only where decoding must stop before decrypting.
func (pb *pfxBuilder) addEncrypted(t testing.TB, iter int) {
	t.Helper()
	params, err := asn1.Marshal(pbeParams{Salt: []byte("saltsalt"), Iterations: iter})
	if err != nil {
		t.Fatal(err)
	}
	ed := encryptedData{Info: encryptedContentInfo{
		ContentType: oidData,
		Algorithm:   algID{Algorithm: oidPBEWithSHA3DES, Parameters: asn1.RawValue{FullBytes: params}},
		Content:     make([]byte, 16),
	}}
	pb.infos = append(pb.infos, contentInfo{ContentType: oidEncryptedData, Content: explicit(t, ed)})
}

func (pb *pfxBuilder) bytes(t testing.TB, macIter int) []byte {
	t.Helper()
	authSafe, err := asn1.Marshal(pb.infos)
	if err != nil {
		t.Fatal(err)
	}
	salt := []byte("macsalt!")
	m := hmac.New(sha1.New, kdf(sha1.New, 64, 20, 3, salt, bmpPassword(pb.pass), macIter))
	m.Write(authSafe)
	out, err := asn1.Marshal(pfx{
		Version:  3,
		AuthSafe: contentInfo{ContentType: oidData, Content: explicit(t, authSafe)},
		MacData: macData{
			Mac:        digestInfo{Algorithm: algID{Algorithm: oidSHA1}, Digest: m.Sum(nil)},
			MacSalt:    salt,
			Iterations: macIter,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// bytesNoMAC is bytes without MacData.
func (pb *pfxBuilder) bytesNoMAC(t testing.TB) []byte {
	t.Helper()
	authSafe, err := asn1.Marshal(pb.infos)
	if err != nil {
		t.Fatal(err)
	}
	out, err := asn1.Marshal(struct {
		Version  int
		AuthSafe contentInfo
	}{3, contentInfo{ContentType: oidData, Content: explicit(t, authSafe)}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// smallPFX builds a small Ed25519 key and certificate file: a certificate
// bag and n shrouded key bags (3DES, iter iterations) in one Data content.
func smallPFX(t testing.TB, pass string, iter, n int) (*pfxBuilder, ed25519.PrivateKey) {
	t.Helper()
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "bags"}}
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := asn1.Marshal(certBag{ID: oidX509Cert, Data: certDER})
	if err != nil {
		t.Fatal(err)
	}
	bags := []safeBag{{ID: oidCertBag, Value: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: cb}}}
	for i := 0; i < n; i++ {
		alg, enc := pbe3DES(t, keyDER, pass, iter)
		bags = append(bags, safeBag{ID: oidShroudedKeyBag, Value: explicit(t, encryptedPrivateKeyInfo{Algorithm: alg, Data: enc})})
	}
	pb := &pfxBuilder{pass: pass}
	pb.addData(t, bags)
	return pb, priv
}

// A file may not multiply the per-derivation cap by its number of bags.
func TestDecodeTotalBudget(t *testing.T) {
	// Three encrypted contents at 900k iterations each are under the
	// per-derivation cap but need 5.4M in total (key and IV each), over
	// the 2M default.
	pb := &pfxBuilder{pass: "pw"}
	for i := 0; i < 3; i++ {
		pb.addEncrypted(t, 900_000)
	}
	data := pb.bytes(t, 1)
	start := time.Now()
	if _, _, err := Decode(data, "pw"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Decode: got %v, want ErrTooLarge", err)
	}
	if d := time.Since(start); d > testutil.Scale(time.Second) {
		t.Errorf("Decode ran key derivations before refusing (%v)", d)
	}

	// Shrouded key bags are charged as they are decrypted.
	pb, priv := smallPFX(t, "pw", 100, 5)
	data = pb.bytes(t, 1)
	key, leaf, err := Decode(data, "pw")
	if err != nil {
		t.Fatalf("Decode of five shrouded bags: %v", err)
	}
	if !priv.Equal(key) || leaf.Subject.CommonName != "bags" {
		t.Fatalf("Decode: key %T leaf %v", key, leaf.Subject)
	}
	// MAC 1 + 3 bags x 200 = 601 fits in 700; the fourth bag does not.
	if _, _, _, err := DecodeChainWith(data, "pw", &DecodeOptions{MaxTotalIterations: 700}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxTotalIterations 700: got %v, want ErrTooLarge", err)
	}
	if _, _, _, err := DecodeChainWith(data, "pw", &DecodeOptions{MaxTotalIterations: 1001}); err != nil {
		t.Fatalf("MaxTotalIterations 1001: %v", err)
	}
	if _, _, _, err := DecodeChainWith(data, "pw", &DecodeOptions{MaxBags: 5}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxBags 5: got %v, want ErrTooLarge", err)
	}
	if _, _, _, err := DecodeChainWith(data, "pw", &DecodeOptions{MaxBags: 6}); err != nil {
		t.Fatalf("MaxBags 6: %v", err)
	}
}

// PBMAC1 (RFC 9579) is not supported and must not be skipped like a
// missing MAC.
func TestDecodePBMAC1Rejected(t *testing.T) {
	pb, _ := smallPFX(t, "pw", 1, 1)
	var p pfx
	if _, err := asn1.Unmarshal(pb.bytes(t, 1), &p); err != nil {
		t.Fatal(err)
	}
	p.MacData.Mac.Algorithm.Algorithm = oidPBMAC1
	data, err := asn1.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []*DecodeOptions{nil, {AllowNoMAC: true}} {
		_, _, _, err := DecodeChainWith(data, "pw", o)
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "PBMAC1") {
			t.Errorf("%+v: got %v, want ErrUnsupported naming PBMAC1", o, err)
		}
	}
}
