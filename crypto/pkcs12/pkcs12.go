// Package pkcs12 reads PKCS#12 (.p12 / .pfx) files: the private key, its
// certificate and any CA certificates. It understands the modern OpenSSL 3
// layout (PBES2 with PBKDF2 and AES, HMAC-SHA256 MAC) and the legacy one
// (pbeWithSHAAnd3-KeyTripleDES-CBC, pbeWithSHAAnd40BitRC2-CBC, SHA-1 MAC).
package pkcs12

import (
	"bytes"
	"crypto"
	"crypto/cipher"
	"crypto/des"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"hash"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/crypto/pkcs8"
)

// ErrIncorrectPassword is returned when the MAC does not verify or a bag
// does not decrypt.
var ErrIncorrectPassword = errors.New("pkcs12: wrong password")

var (
	oidData          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidEncryptedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 6}

	oidKeyBag         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 1}
	oidShroudedKeyBag = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 2}
	oidCertBag        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 3}
	oidX509Cert       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 22, 1}
	oidLocalKeyID     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 21}

	oidPBEWithSHA3DES   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 3}
	oidPBEWithSHA2DES   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 4}
	oidPBEWithSHARC2128 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 5}
	oidPBEWithSHARC240  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 6}
	oidPBES2            = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}

	oidSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA224 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 4}
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
)

type algID struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type pfx struct {
	Version  int
	AuthSafe contentInfo
	MacData  macData `asn1:"optional"`
}

type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"tag:0,explicit,optional"`
}

type macData struct {
	Mac        digestInfo
	MacSalt    []byte
	Iterations int `asn1:"optional,default:1"`
}

type digestInfo struct {
	Algorithm algID
	Digest    []byte
}

type encryptedData struct {
	Version int
	Info    encryptedContentInfo
}

type encryptedContentInfo struct {
	ContentType asn1.ObjectIdentifier
	Algorithm   algID
	Content     []byte `asn1:"tag:0,optional"`
}

type safeBag struct {
	ID         asn1.ObjectIdentifier
	Value      asn1.RawValue     `asn1:"tag:0,explicit"`
	Attributes []pkcs12Attribute `asn1:"set,optional"`
}

type pkcs12Attribute struct {
	ID    asn1.ObjectIdentifier
	Value asn1.RawValue `asn1:"set"`
}

type certBag struct {
	ID   asn1.ObjectIdentifier
	Data []byte `asn1:"tag:0,explicit"`
}

type pbeParams struct {
	Salt       []byte
	Iterations int
}

type encryptedPrivateKeyInfo struct {
	Algorithm algID
	Data      []byte
}

// Decode reads a PKCS#12 file. It returns the private key, the certificate
// that belongs to it and the remaining certificates (usually the CA chain).
func Decode(data []byte, password string) (key crypto.PrivateKey, leaf *x509.Certificate, chain []*x509.Certificate, err error) {
	var p pfx
	rest, err := asn1.Unmarshal(data, &p)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	if len(rest) != 0 {
		return nil, nil, nil, errors.New("pkcs12: trailing data")
	}
	if p.Version != 3 {
		return nil, nil, nil, fmt.Errorf("pkcs12: unsupported version %d", p.Version)
	}
	if !p.AuthSafe.ContentType.Equal(oidData) {
		return nil, nil, nil, errors.New("pkcs12: only password integrity mode is supported")
	}
	var authSafe []byte
	if _, err := asn1.Unmarshal(p.AuthSafe.Content.Bytes, &authSafe); err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	// The BMPString password: OpenSSL treats an empty password as either
	// zero bytes or a lone terminator depending on version, so try both.
	bmp := bmpPassword(password)
	if len(p.MacData.Mac.Algorithm.Algorithm) > 0 {
		ok, err := verifyMAC(&p.MacData, authSafe, bmp)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok && password == "" {
			bmp = nil
			ok, _ = verifyMAC(&p.MacData, authSafe, bmp)
		}
		if !ok {
			return nil, nil, nil, ErrIncorrectPassword
		}
	}

	var infos []contentInfo
	if _, err := asn1.Unmarshal(authSafe, &infos); err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	type keyEntry struct {
		key crypto.PrivateKey
		id  []byte
	}
	type certEntry struct {
		cert *x509.Certificate
		id   []byte
	}
	var keys []keyEntry
	var certs []certEntry
	for _, ci := range infos {
		var contents []byte
		switch {
		case ci.ContentType.Equal(oidData):
			if _, err := asn1.Unmarshal(ci.Content.Bytes, &contents); err != nil {
				return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
			}
		case ci.ContentType.Equal(oidEncryptedData):
			var ed encryptedData
			if _, err := asn1.Unmarshal(ci.Content.Bytes, &ed); err != nil {
				return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
			}
			if contents, err = decrypt(ed.Info.Algorithm, ed.Info.Content, password, bmp); err != nil {
				return nil, nil, nil, err
			}
		default:
			return nil, nil, nil, fmt.Errorf("pkcs12: unsupported content type %v", ci.ContentType)
		}
		var bags []safeBag
		if _, err := asn1.Unmarshal(contents, &bags); err != nil {
			return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
		}
		for _, b := range bags {
			id := localKeyID(b.Attributes)
			switch {
			case b.ID.Equal(oidCertBag):
				var cb certBag
				if _, err := asn1.Unmarshal(b.Value.Bytes, &cb); err != nil {
					return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
				}
				if !cb.ID.Equal(oidX509Cert) {
					continue
				}
				c, err := x509.ParseCertificate(cb.Data)
				if err != nil {
					return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
				}
				certs = append(certs, certEntry{c, id})
			case b.ID.Equal(oidKeyBag), b.ID.Equal(oidShroudedKeyBag):
				der := b.Value.Bytes
				if b.ID.Equal(oidShroudedKeyBag) {
					var epki encryptedPrivateKeyInfo
					if _, err := asn1.Unmarshal(der, &epki); err != nil {
						return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
					}
					if epki.Algorithm.Algorithm.Equal(oidPBES2) {
						der, err = pkcs8.DecryptPKCS8(der, []byte(password))
					} else {
						der, err = decrypt(epki.Algorithm, epki.Data, password, bmp)
					}
					if err != nil {
						return nil, nil, nil, ErrIncorrectPassword
					}
				}
				k, err := parseKey(der)
				if err != nil {
					return nil, nil, nil, err
				}
				keys = append(keys, keyEntry{k, id})
			}
		}
	}
	if len(keys) == 0 {
		return nil, nil, nil, errors.New("pkcs12: no private key found")
	}
	key = keys[0].key
	leafIdx := -1
	for i, c := range certs {
		if keys[0].id != nil && bytes.Equal(c.id, keys[0].id) {
			leafIdx = i
			break
		}
	}
	if leafIdx < 0 {
		for i, c := range certs {
			if samePublicKey(key, c.cert.PublicKey) {
				leafIdx = i
				break
			}
		}
	}
	if leafIdx < 0 {
		return nil, nil, nil, errors.New("pkcs12: no certificate matches the private key")
	}
	leaf = certs[leafIdx].cert
	for i, c := range certs {
		if i != leafIdx {
			chain = append(chain, c.cert)
		}
	}
	return key, leaf, chain, nil
}

func parseKey(der []byte) (crypto.PrivateKey, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k, nil
	}
	return nil, ErrIncorrectPassword
}

func samePublicKey(priv crypto.PrivateKey, pub crypto.PublicKey) bool {
	type equaler interface{ Equal(crypto.PublicKey) bool }
	var kp crypto.PublicKey
	switch k := priv.(type) {
	case *rsa.PrivateKey:
		kp = &k.PublicKey
	case *ecdsa.PrivateKey:
		kp = &k.PublicKey
	case ed25519.PrivateKey:
		kp = k.Public()
	default:
		return false
	}
	e, ok := kp.(equaler)
	return ok && e.Equal(pub)
}

func localKeyID(attrs []pkcs12Attribute) []byte {
	for _, a := range attrs {
		if a.ID.Equal(oidLocalKeyID) {
			var id []byte
			if _, err := asn1.Unmarshal(a.Value.Bytes, &id); err == nil {
				return id
			}
		}
	}
	return nil
}

func bmpPassword(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, 2*len(u)+2)
	for _, c := range u {
		out = append(out, byte(c>>8), byte(c))
	}
	return append(out, 0, 0)
}

func hashFor(oid asn1.ObjectIdentifier) (func() hash.Hash, int, error) {
	switch {
	case oid.Equal(oidSHA1):
		return sha1.New, 64, nil
	case oid.Equal(oidSHA224):
		return sha256.New224, 64, nil
	case oid.Equal(oidSHA256):
		return sha256.New, 64, nil
	case oid.Equal(oidSHA384):
		return sha512.New384, 128, nil
	case oid.Equal(oidSHA512):
		return sha512.New, 128, nil
	}
	return nil, 0, fmt.Errorf("pkcs12: unsupported MAC algorithm %v", oid)
}

func verifyMAC(md *macData, content, bmp []byte) (bool, error) {
	h, v, err := hashFor(md.Mac.Algorithm.Algorithm)
	if err != nil {
		return false, err
	}
	if md.Iterations <= 0 || md.Iterations > 10_000_000 {
		return false, errors.New("pkcs12: bad MAC iteration count")
	}
	key := kdf(h, v, h().Size(), 3, md.MacSalt, bmp, md.Iterations)
	m := hmac.New(h, key)
	m.Write(content)
	return hmac.Equal(m.Sum(nil), md.Mac.Digest), nil
}

// kdf is the PKCS#12 key derivation function (RFC 7292 appendix B.2).
func kdf(h func() hash.Hash, v, size int, id byte, salt, pass []byte, iter int) []byte {
	D := bytes.Repeat([]byte{id}, v)
	fill := func(b []byte) []byte {
		if len(b) == 0 {
			return nil
		}
		n := v * ((len(b) + v - 1) / v)
		out := make([]byte, n)
		for i := range out {
			out[i] = b[i%len(b)]
		}
		return out
	}
	I := append(fill(salt), fill(pass)...)
	var out []byte
	for len(out) < size {
		hh := h()
		hh.Write(D)
		hh.Write(I)
		A := hh.Sum(nil)
		for i := 1; i < iter; i++ {
			hh.Reset()
			hh.Write(A)
			A = hh.Sum(A[:0])
		}
		out = append(out, A...)
		if len(out) >= size {
			break
		}
		B := make([]byte, v)
		for i := range B {
			B[i] = A[i%len(A)]
		}
		for j := 0; j < len(I); j += v {
			// I_j = (I_j + B + 1) mod 2^(8v)
			carry := 1
			for k := v - 1; k >= 0; k-- {
				s := int(I[j+k]) + int(B[k]) + carry
				I[j+k] = byte(s)
				carry = s >> 8
			}
		}
	}
	return out[:size]
}

func decrypt(alg algID, data []byte, password string, bmp []byte) ([]byte, error) {
	if alg.Algorithm.Equal(oidPBES2) {
		// PBES2 inside PKCS#12 uses the password as plain UTF-8 bytes.
		der, err := asn1.Marshal(encryptedPrivateKeyInfo{Algorithm: alg, Data: data})
		if err != nil {
			return nil, err
		}
		out, err := pkcs8.DecryptPKCS8(der, []byte(password))
		if err != nil {
			return nil, ErrIncorrectPassword
		}
		return out, nil
	}
	var p pbeParams
	if _, err := asn1.Unmarshal(alg.Parameters.FullBytes, &p); err != nil {
		return nil, fmt.Errorf("pkcs12: %w", err)
	}
	if p.Iterations <= 0 || p.Iterations > 10_000_000 {
		return nil, errors.New("pkcs12: bad iteration count")
	}
	var block cipher.Block
	switch {
	case alg.Algorithm.Equal(oidPBEWithSHA3DES), alg.Algorithm.Equal(oidPBEWithSHA2DES):
		key := kdf(sha1.New, 64, 24, 1, p.Salt, bmp, p.Iterations)
		if alg.Algorithm.Equal(oidPBEWithSHA2DES) {
			key = append(key[:16:16], key[:8]...)
		}
		block, _ = des.NewTripleDESCipher(key)
	case alg.Algorithm.Equal(oidPBEWithSHARC240):
		block = newRC2(kdf(sha1.New, 64, 5, 1, p.Salt, bmp, p.Iterations), 40)
	case alg.Algorithm.Equal(oidPBEWithSHARC2128):
		block = newRC2(kdf(sha1.New, 64, 16, 1, p.Salt, bmp, p.Iterations), 128)
	default:
		return nil, fmt.Errorf("pkcs12: unsupported encryption %v", alg.Algorithm)
	}
	iv := kdf(sha1.New, 64, 8, 2, p.Salt, bmp, p.Iterations)
	if len(data) == 0 || len(data)%8 != 0 {
		return nil, ErrIncorrectPassword
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > 8 {
		return nil, ErrIncorrectPassword
	}
	for _, c := range out[len(out)-pad:] {
		if int(c) != pad {
			return nil, ErrIncorrectPassword
		}
	}
	return out[:len(out)-pad], nil
}
