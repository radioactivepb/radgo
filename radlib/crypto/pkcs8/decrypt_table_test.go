package pkcs8

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/asn1"
	"errors"
	"hash"
	"strings"
	"testing"
)

type encOpts struct {
	pbes    asn1.ObjectIdentifier
	kdf     asn1.ObjectIdentifier
	prf     asn1.ObjectIdentifier // nil: omit
	enc     asn1.ObjectIdentifier
	iter    int
	keyLen  int
	ivLen   int
	badIV   bool
	h       func() hash.Hash
	keySize int
	newBlk  func([]byte) (cipher.Block, error)
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := asn1.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func raw(t *testing.T, v any) asn1.RawValue {
	return asn1.RawValue{FullBytes: mustMarshal(t, v)}
}

// build makes an EncryptedPrivateKeyInfo around plain with the options.
func build(t *testing.T, o encOpts, password string, plain []byte) []byte {
	t.Helper()
	salt := []byte("saltsalt")
	kp := pbkdf2Params{Salt: salt, Iter: o.iter, KeyLength: o.keyLen}
	if o.prf != nil {
		kp.PRF = algID{Algorithm: o.prf, Parameters: asn1.NullRawValue}
	}
	key, err := pbkdf2.Key(o.h, password, salt, o.iter, o.keySize)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := o.newBlk(key)
	if err != nil {
		t.Fatal(err)
	}
	iv := bytes.Repeat([]byte{7}, blk.BlockSize())
	pad := blk.BlockSize() - len(plain)%blk.BlockSize()
	data := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(data, data)
	var ivEnc any = iv
	if o.badIV {
		ivEnc = 5
	}
	p := pbes2Params{
		KDF: algID{Algorithm: o.kdf, Parameters: raw(t, kp)},
		Enc: algID{Algorithm: o.enc, Parameters: raw(t, ivEnc)},
	}
	return mustMarshal(t, encryptedInfo{
		Algo: algID{Algorithm: o.pbes, Parameters: raw(t, p)},
		Data: data,
	})
}

func base() encOpts {
	return encOpts{pbes: oidPBES2, kdf: oidPBKDF2, prf: oidHMACSHA256, enc: oidAES256CBC,
		iter: 10, h: sha256.New, keySize: 32, newBlk: aes.NewCipher}
}

func TestDecryptPKCS8Schemes(t *testing.T) {
	plain := []byte("pretend this is a PrivateKeyInfo")
	tests := []struct {
		name string
		mod  func(*encOpts)
	}{
		{"aes256 sha256", func(o *encOpts) {}},
		{"aes128 sha1 default prf", func(o *encOpts) {
			o.enc, o.keySize, o.prf, o.h = oidAES128CBC, 16, nil, sha1.New
		}},
		{"aes192 sha1 explicit", func(o *encOpts) {
			o.enc, o.keySize, o.prf, o.h = oidAES192CBC, 24, oidHMACSHA1, sha1.New
		}},
		{"aes256 sha224", func(o *encOpts) { o.prf, o.h = oidHMACSHA224, sha256.New224 }},
		{"aes256 sha384", func(o *encOpts) { o.prf, o.h = oidHMACSHA384, sha512.New384 }},
		{"aes256 sha512", func(o *encOpts) { o.prf, o.h = oidHMACSHA512, sha512.New }},
		{"3des", func(o *encOpts) { o.enc, o.keySize, o.newBlk = oidDESEDE3CBC, 24, des.NewTripleDESCipher }},
		{"matching key length", func(o *encOpts) { o.keyLen = 32 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := base()
			tc.mod(&o)
			der := build(t, o, "pw", plain)
			got, err := DecryptPKCS8(der, []byte("pw"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, plain) {
				t.Errorf("plaintext = %q, want %q", got, plain)
			}
			if _, err := DecryptPKCS8(der, []byte("wrong")); err == nil {
				// A wrong password can in rare cases yield valid padding;
				// only the sentinel is checked when it fails.
				t.Log("wrong password decrypted with valid padding")
			} else if !errors.Is(err, ErrIncorrectPassword) {
				t.Errorf("wrong password err = %v, want ErrIncorrectPassword", err)
			}
		})
	}
}

func TestDecryptPKCS8Errors(t *testing.T) {
	plain := []byte("x")
	oid := asn1.ObjectIdentifier{1, 2, 3, 4}
	tests := []struct {
		name string
		der  func(t *testing.T) []byte
		want string
	}{
		{"not DER", func(*testing.T) []byte { return []byte("nope") }, "pkcs8:"},
		{"empty", func(*testing.T) []byte { return nil }, "pkcs8:"},
		{"not PBES2", func(t *testing.T) []byte {
			o := base()
			o.pbes = oid
			return build(t, o, "pw", plain)
		}, "unsupported encryption scheme"},
		{"not PBKDF2", func(t *testing.T) []byte {
			o := base()
			o.kdf = oid
			return build(t, o, "pw", plain)
		}, "unsupported key derivation"},
		{"unknown PRF", func(t *testing.T) []byte {
			o := base()
			o.prf = oid
			return build(t, o, "pw", plain)
		}, "unsupported PRF"},
		{"unknown cipher", func(t *testing.T) []byte {
			o := base()
			o.enc = oid
			return build(t, o, "pw", plain)
		}, "unsupported cipher"},
		{"iv not octet string", func(t *testing.T) []byte {
			o := base()
			o.badIV = true
			return build(t, o, "pw", plain)
		}, "pkcs8:"},
		{"zero iterations", func(t *testing.T) []byte {
			o := base()
			o.iter = 0
			o.h = sha256.New
			// build cannot derive a key with 0 iterations; use 1 then patch.
			o.iter = 1
			der := build(t, o, "pw", plain)
			return patchIter(t, der, 0)
		}, "bad iteration count"},
		{"too many iterations", func(t *testing.T) []byte {
			o := base()
			o.iter = 1
			return patchIter(t, build(t, o, "pw", plain), 10_000_001)
		}, "bad iteration count"},
		{"key length mismatch", func(t *testing.T) []byte {
			o := base()
			o.keyLen = 16
			return build(t, o, "pw", plain)
		}, "key length does not match"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecryptPKCS8(tc.der(t), []byte("pw"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

// patchIter rewrites the PBKDF2 iteration count of a DER built by build.
func patchIter(t *testing.T, der []byte, iter int) []byte {
	t.Helper()
	var ei encryptedInfo
	if _, err := asn1.Unmarshal(der, &ei); err != nil {
		t.Fatal(err)
	}
	var p pbes2Params
	if _, err := asn1.Unmarshal(ei.Algo.Parameters.FullBytes, &p); err != nil {
		t.Fatal(err)
	}
	var kp pbkdf2Params
	if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &kp); err != nil {
		t.Fatal(err)
	}
	kp.Iter = iter
	p.KDF.Parameters = raw(t, kp)
	ei.Algo.Parameters = raw(t, p)
	return mustMarshal(t, ei)
}

func TestCBCDecryptShapeErrors(t *testing.T) {
	key := make([]byte, 16)
	iv := make([]byte, 16)
	tests := []struct {
		name string
		iv   []byte
		data []byte
	}{
		{"short iv", iv[:8], make([]byte, 16)},
		{"no data", iv, nil},
		{"partial block", iv, make([]byte, 17)},
		{"bad padding", iv, make([]byte, 16)},
	}
	for _, tc := range tests {
		if _, err := cbcDecrypt(aes.NewCipher, key, tc.iv, tc.data); !errors.Is(err, ErrIncorrectPassword) {
			t.Errorf("%s: err = %v, want ErrIncorrectPassword", tc.name, err)
		}
	}
	if _, err := cbcDecrypt(aes.NewCipher, key[:5], iv, make([]byte, 16)); err == nil {
		t.Error("bad key size: want error")
	}
}
