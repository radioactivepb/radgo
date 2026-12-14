// Package pkcs8 decrypts password-protected private keys: PKCS#8
// "ENCRYPTED PRIVATE KEY" (PBES2 with PBKDF2 and AES-CBC or 3DES-CBC) and
// legacy OpenSSL PEM encryption (Proc-Type: 4,ENCRYPTED).
//
// # Quick start
//
//	blk, _ := pem.Decode(data)
//	plain, err := pkcs8.DecryptPEM(blk, password)
//	if err != nil {
//		return err
//	}
//	key, err := x509.ParsePKCS8PrivateKey(plain.Bytes)
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package pkcs8

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"strings"
)

// ErrIncorrectPassword means decryption produced invalid data.
var ErrIncorrectPassword = errors.New("pkcs8: decryption failed (wrong password?)")

var (
	oidPBES2      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidHMACSHA1   = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 7}
	oidHMACSHA224 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 8}
	oidHMACSHA256 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidHMACSHA384 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 10}
	oidHMACSHA512 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 11}
	oidAES128CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidDESEDE3CBC = asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}
)

type algID struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type encryptedInfo struct {
	Algo algID
	Data []byte
}

type pbes2Params struct {
	KDF algID
	Enc algID
}

type pbkdf2Params struct {
	Salt      []byte
	Iter      int
	KeyLength int   `asn1:"optional"`
	PRF       algID `asn1:"optional"`
}

// DecryptPKCS8 decrypts DER-encoded EncryptedPrivateKeyInfo and returns the
// PKCS#8 PrivateKeyInfo DER.
func DecryptPKCS8(der, password []byte) ([]byte, error) {
	var ei encryptedInfo
	if _, err := asn1.Unmarshal(der, &ei); err != nil {
		return nil, fmt.Errorf("pkcs8: %w", err)
	}
	if !ei.Algo.Algorithm.Equal(oidPBES2) {
		return nil, fmt.Errorf("pkcs8: unsupported encryption scheme %v (only PBES2)", ei.Algo.Algorithm)
	}
	var p pbes2Params
	if _, err := asn1.Unmarshal(ei.Algo.Parameters.FullBytes, &p); err != nil {
		return nil, fmt.Errorf("pkcs8: %w", err)
	}
	if !p.KDF.Algorithm.Equal(oidPBKDF2) {
		return nil, fmt.Errorf("pkcs8: unsupported key derivation %v (only PBKDF2)", p.KDF.Algorithm)
	}
	var kp pbkdf2Params
	if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &kp); err != nil {
		return nil, fmt.Errorf("pkcs8: %w", err)
	}
	var h func() hash.Hash
	switch {
	case len(kp.PRF.Algorithm) == 0 || kp.PRF.Algorithm.Equal(oidHMACSHA1):
		h = sha1.New
	case kp.PRF.Algorithm.Equal(oidHMACSHA224):
		h = sha256.New224
	case kp.PRF.Algorithm.Equal(oidHMACSHA256):
		h = sha256.New
	case kp.PRF.Algorithm.Equal(oidHMACSHA384):
		h = sha512.New384
	case kp.PRF.Algorithm.Equal(oidHMACSHA512):
		h = sha512.New
	default:
		return nil, fmt.Errorf("pkcs8: unsupported PRF %v", kp.PRF.Algorithm)
	}
	var keyLen int
	var newBlock func([]byte) (cipher.Block, error)
	switch {
	case p.Enc.Algorithm.Equal(oidAES128CBC):
		keyLen, newBlock = 16, aes.NewCipher
	case p.Enc.Algorithm.Equal(oidAES192CBC):
		keyLen, newBlock = 24, aes.NewCipher
	case p.Enc.Algorithm.Equal(oidAES256CBC):
		keyLen, newBlock = 32, aes.NewCipher
	case p.Enc.Algorithm.Equal(oidDESEDE3CBC):
		keyLen, newBlock = 24, des.NewTripleDESCipher
	default:
		return nil, fmt.Errorf("pkcs8: unsupported cipher %v", p.Enc.Algorithm)
	}
	var iv []byte
	if _, err := asn1.Unmarshal(p.Enc.Parameters.FullBytes, &iv); err != nil {
		return nil, fmt.Errorf("pkcs8: %w", err)
	}
	if kp.Iter <= 0 || kp.Iter > 10_000_000 {
		return nil, errors.New("pkcs8: bad iteration count")
	}
	if kp.KeyLength != 0 && kp.KeyLength != keyLen {
		return nil, errors.New("pkcs8: key length does not match the cipher")
	}
	key, err := pbkdf2.Key(h, string(password), kp.Salt, kp.Iter, keyLen)
	if err != nil {
		return nil, err
	}
	return cbcDecrypt(newBlock, key, iv, ei.Data)
}

func cbcDecrypt(newBlock func([]byte) (cipher.Block, error), key, iv, data []byte) ([]byte, error) {
	b, err := newBlock(key)
	if err != nil {
		return nil, err
	}
	bs := b.BlockSize()
	if len(iv) != bs || len(data) == 0 || len(data)%bs != 0 {
		return nil, ErrIncorrectPassword
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > bs {
		return nil, ErrIncorrectPassword
	}
	for _, c := range out[len(out)-pad:] {
		if int(c) != pad {
			return nil, ErrIncorrectPassword
		}
	}
	return out[:len(out)-pad], nil
}

// IsEncrypted reports whether a PEM block is password-protected.
func IsEncrypted(b *pem.Block) bool {
	return b.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(b.Headers["Proc-Type"], "ENCRYPTED")
}

// DecryptPEM decrypts an encrypted PEM block, returning a plain block of
// type "PRIVATE KEY" (for PKCS#8) or the original type (legacy).
func DecryptPEM(b *pem.Block, password []byte) (*pem.Block, error) {
	if b.Type == "ENCRYPTED PRIVATE KEY" {
		der, err := DecryptPKCS8(b.Bytes, password)
		if err != nil {
			return nil, err
		}
		if _, err := x509.ParsePKCS8PrivateKey(der); err != nil {
			return nil, ErrIncorrectPassword
		}
		return &pem.Block{Type: "PRIVATE KEY", Bytes: der}, nil
	}
	if !strings.Contains(b.Headers["Proc-Type"], "ENCRYPTED") {
		return b, nil
	}
	alg, ivHex, ok := strings.Cut(b.Headers["DEK-Info"], ",")
	if !ok {
		return nil, errors.New("pkcs8: missing DEK-Info")
	}
	iv, err := hex.DecodeString(strings.TrimSpace(ivHex))
	if err != nil {
		return nil, errors.New("pkcs8: bad DEK-Info IV")
	}
	var keyLen int
	var newBlock func([]byte) (cipher.Block, error)
	switch strings.ToUpper(strings.TrimSpace(alg)) {
	case "AES-128-CBC":
		keyLen, newBlock = 16, aes.NewCipher
	case "AES-192-CBC":
		keyLen, newBlock = 24, aes.NewCipher
	case "AES-256-CBC":
		keyLen, newBlock = 32, aes.NewCipher
	case "DES-EDE3-CBC":
		keyLen, newBlock = 24, des.NewTripleDESCipher
	case "DES-CBC":
		keyLen, newBlock = 8, des.NewCipher
	default:
		return nil, fmt.Errorf("pkcs8: unsupported PEM cipher %s", alg)
	}
	if len(iv) < 8 {
		return nil, errors.New("pkcs8: bad DEK-Info IV")
	}
	// OpenSSL EVP_BytesToKey with MD5, one iteration, salt = first 8 IV bytes.
	var key, prev []byte
	for len(key) < keyLen {
		h := md5.New()
		h.Write(prev)
		h.Write(password)
		h.Write(iv[:8])
		prev = h.Sum(nil)
		key = append(key, prev...)
	}
	der, err := cbcDecrypt(newBlock, key[:keyLen], iv, b.Bytes)
	if err != nil {
		return nil, err
	}
	return &pem.Block{Type: b.Type, Bytes: der}, nil
}
