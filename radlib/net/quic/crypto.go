package quic

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"hash"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
)

var initialSaltV1 = []byte{0x38, 0x76, 0x2c, 0xf7, 0xf5, 0x59, 0x34, 0xb3, 0x4d, 0x17,
	0x9a, 0xe6, 0xa4, 0xc8, 0x0c, 0xad, 0xcc, 0xbb, 0x7f, 0x0a}

var (
	retryKeyV1   = []byte{0xbe, 0x0c, 0x69, 0x0b, 0x9f, 0x66, 0x57, 0x5a, 0x1d, 0x76, 0x6b, 0x54, 0xe3, 0x68, 0xc8, 0x4e}
	retryNonceV1 = []byte{0x46, 0x15, 0x99, 0xd3, 0x5d, 0x63, 0x2b, 0xf2, 0x23, 0x98, 0x25, 0xbb}
)

// hkdfExpandLabel implements HKDF-Expand-Label from RFC 8446 7.1 with an
// empty context.
func hkdfExpandLabel(h func() hash.Hash, secret []byte, label string, n int) []byte {
	full := "tls13 " + label
	info := make([]byte, 0, 4+len(full))
	info = binary.BigEndian.AppendUint16(info, uint16(n))
	info = append(info, byte(len(full)))
	info = append(info, full...)
	info = append(info, 0)
	out, err := hkdf.Expand(h, secret, string(info), n)
	if err != nil {
		panic(err)
	}
	return out
}

type hpFunc func(sample []byte) [5]byte

// keys protects packets in one direction at one encryption level.
type keys struct {
	suite  uint16
	secret []byte
	aead   cipher.AEAD
	iv     []byte
	hp     hpFunc
}

func suiteParams(suite uint16) (func() hash.Hash, int, error) {
	switch suite {
	case tls.TLS_AES_128_GCM_SHA256:
		return sha256.New, 16, nil
	case tls.TLS_AES_256_GCM_SHA384:
		return sha512.New384, 32, nil
	case tls.TLS_CHACHA20_POLY1305_SHA256:
		return sha256.New, 32, nil
	}
	return nil, 0, errors.New("quic: unsupported cipher suite")
}

func newKeys(suite uint16, secret []byte) (*keys, error) {
	h, klen, err := suiteParams(suite)
	if err != nil {
		return nil, err
	}
	key := hkdfExpandLabel(h, secret, "quic key", klen)
	iv := hkdfExpandLabel(h, secret, "quic iv", 12)
	hpKey := hkdfExpandLabel(h, secret, "quic hp", klen)
	k := &keys{suite: suite, secret: secret, iv: iv}
	if suite == tls.TLS_CHACHA20_POLY1305_SHA256 {
		if k.aead, err = chacha20poly1305.New(key); err != nil {
			return nil, err
		}
		k.hp = func(sample []byte) [5]byte {
			var m [5]byte
			ctr := binary.LittleEndian.Uint32(sample)
			chacha20poly1305.XORKeyStream(m[:], m[:], hpKey, sample[4:16], ctr)
			return m
		}
		return k, nil
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if k.aead, err = cipher.NewGCM(blk); err != nil {
		return nil, err
	}
	hpBlk, err := aes.NewCipher(hpKey)
	if err != nil {
		return nil, err
	}
	k.hp = func(sample []byte) [5]byte {
		var out [16]byte
		hpBlk.Encrypt(out[:], sample[:16])
		return [5]byte(out[:5])
	}
	return k, nil
}

// next derives the keys for the following key phase (RFC 9001 6). Header
// protection keys do not change.
func (k *keys) next() *keys {
	h, _, _ := suiteParams(k.suite)
	secret := hkdfExpandLabel(h, k.secret, "quic ku", len(k.secret))
	nk, err := newKeys(k.suite, secret)
	if err != nil {
		panic(err)
	}
	nk.hp = k.hp
	return nk
}

func (k *keys) nonce(pn uint64) []byte {
	n := make([]byte, 12)
	copy(n, k.iv)
	for i := 0; i < 8; i++ {
		n[11-i] ^= byte(pn >> (8 * i))
	}
	return n
}

// initialKeys derives the client and server Initial keys from the
// destination connection ID chosen by the client (RFC 9001 5.2).
func initialKeys(dcid []byte) (client, server *keys) {
	initial, err := hkdf.Extract(sha256.New, dcid, initialSaltV1)
	if err != nil {
		panic(err)
	}
	cs := hkdfExpandLabel(sha256.New, initial, "client in", 32)
	ss := hkdfExpandLabel(sha256.New, initial, "server in", 32)
	client, _ = newKeys(tls.TLS_AES_128_GCM_SHA256, cs)
	server, _ = newKeys(tls.TLS_AES_128_GCM_SHA256, ss)
	return client, server
}

// retryTagValid checks a Retry packet's integrity tag (RFC 9001 5.8).
func retryTagValid(odcid, pkt []byte) bool {
	if len(pkt) < 16 {
		return false
	}
	pseudo := append([]byte{byte(len(odcid))}, odcid...)
	pseudo = append(pseudo, pkt[:len(pkt)-16]...)
	blk, _ := aes.NewCipher(retryKeyV1)
	g, _ := cipher.NewGCM(blk)
	_, err := g.Open(nil, retryNonceV1, pkt[len(pkt)-16:], pseudo)
	return err == nil
}
