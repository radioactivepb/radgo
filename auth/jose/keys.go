package jose

import (
	"crypto"
	"crypto/aes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/binary"
	"errors"
)

// goKey strips a *Key wrapper.
func goKey(key any) any {
	if k, ok := key.(*Key); ok {
		return k.Key
	}
	return key
}

func isRSA(key any) bool {
	switch k := goKey(key).(type) {
	case *rsa.PublicKey, *rsa.PrivateKey:
		return true
	case crypto.Signer:
		_, ok := k.Public().(*rsa.PublicKey)
		return ok
	case crypto.Decrypter:
		_, ok := k.Public().(*rsa.PublicKey)
		return ok
	}
	return false
}

func isEd25519(key any) bool {
	switch k := goKey(key).(type) {
	case ed25519.PublicKey, ed25519.PrivateKey:
		return true
	case crypto.Signer:
		_, ok := k.Public().(ed25519.PublicKey)
		return ok
	}
	return false
}

func ecCurveOf(key any) elliptic.Curve {
	switch k := goKey(key).(type) {
	case *ecdsa.PublicKey:
		return k.Curve
	case *ecdsa.PrivateKey:
		return k.Curve
	case crypto.Signer:
		if p, ok := k.Public().(*ecdsa.PublicKey); ok {
			return p.Curve
		}
	}
	return nil
}

// ecdhCurveOf returns the ECDH curve of a key usable for ECDH-ES.
func ecdhCurveOf(key any) ecdh.Curve {
	switch k := goKey(key).(type) {
	case *ecdh.PublicKey:
		return k.Curve()
	case *ecdh.PrivateKey:
		return k.Curve()
	}
	if c := ecCurveOf(key); c != nil {
		if _, ec, err := curveByName(c.Params().Name); err == nil {
			return ec
		}
	}
	return nil
}

func toECDHPublic(key any) (*ecdh.PublicKey, error) {
	switch k := goKey(key).(type) {
	case *ecdh.PublicKey:
		return k, nil
	case *ecdh.PrivateKey:
		return k.PublicKey(), nil
	case *ecdsa.PublicKey:
		return k.ECDH()
	case *ecdsa.PrivateKey:
		return k.PublicKey.ECDH()
	}
	return nil, errors.New("jose: ECDH-ES needs an EC (P-256, P-384, P-521) or X25519 key")
}

func toECDHPrivate(key any) (*ecdh.PrivateKey, error) {
	switch k := goKey(key).(type) {
	case *ecdh.PrivateKey:
		return k, nil
	case *ecdsa.PrivateKey:
		return k.ECDH()
	}
	return nil, errors.New("jose: ECDH-ES decryption needs an EC or X25519 private key")
}

// AES key wrap (RFC 3394) with the default IV.

var kwIV = [8]byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}

func aesKeyWrap(kek, cek []byte) ([]byte, error) {
	if len(cek)%8 != 0 || len(cek) < 16 {
		return nil, errors.New("jose: key to wrap must be a multiple of 8 bytes, at least 16")
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	n := len(cek) / 8
	r := make([]byte, len(cek))
	copy(r, cek)
	var a [8]byte
	copy(a[:], kwIV[:])
	var b [16]byte
	for j := 0; j < 6; j++ {
		for i := 0; i < n; i++ {
			copy(b[:8], a[:])
			copy(b[8:], r[i*8:i*8+8])
			block.Encrypt(b[:], b[:])
			t := uint64(n*j + i + 1)
			binary.BigEndian.PutUint64(a[:], binary.BigEndian.Uint64(b[:8])^t)
			copy(r[i*8:], b[8:])
		}
	}
	return append(a[:], r...), nil
}

func aesKeyUnwrap(kek, wrapped []byte) ([]byte, error) {
	if len(wrapped)%8 != 0 || len(wrapped) < 24 {
		return nil, errors.New("jose: wrapped key has an invalid length")
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	n := len(wrapped)/8 - 1
	r := make([]byte, n*8)
	copy(r, wrapped[8:])
	var a [8]byte
	copy(a[:], wrapped[:8])
	var b [16]byte
	for j := 5; j >= 0; j-- {
		for i := n - 1; i >= 0; i-- {
			t := uint64(n*j + i + 1)
			binary.BigEndian.PutUint64(b[:8], binary.BigEndian.Uint64(a[:])^t)
			copy(b[8:], r[i*8:i*8+8])
			block.Decrypt(b[:], b[:])
			copy(a[:], b[:8])
			copy(r[i*8:], b[8:])
		}
	}
	if subtle.ConstantTimeCompare(a[:], kwIV[:]) != 1 {
		return nil, ErrVerification
	}
	return r, nil
}

// concatKDF is the Concat KDF of NIST SP 800-56A with SHA-256, as used by
// ECDH-ES (RFC 7518 section 4.6.2).
func concatKDF(z []byte, alg string, apu, apv []byte, keyBytes int) []byte {
	var other []byte
	lp := func(b []byte) {
		other = binary.BigEndian.AppendUint32(other, uint32(len(b)))
		other = append(other, b...)
	}
	lp([]byte(alg))
	lp(apu)
	lp(apv)
	other = binary.BigEndian.AppendUint32(other, uint32(keyBytes*8))
	var out []byte
	for counter := uint32(1); len(out) < keyBytes; counter++ {
		h := crypto.SHA256.New()
		var c [4]byte
		binary.BigEndian.PutUint32(c[:], counter)
		h.Write(c[:])
		h.Write(z)
		h.Write(other)
		out = h.Sum(out)
	}
	return out[:keyBytes]
}
