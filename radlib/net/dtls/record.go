package dtls

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"hash"

	"git.radon.win/radon/radlib-go/v2/crypto/chacha20poly1305"
)

// Content types.
const (
	typeChangeCipherSpec byte = 20
	typeAlert            byte = 21
	typeHandshake        byte = 22
	typeApplicationData  byte = 23
)

// Protocol versions on the wire.
const (
	versionDTLS10 uint16 = 0xfeff
	versionDTLS12 uint16 = 0xfefd
)

const recordHeaderLen = 13

// maxRecordPlaintext is 2^14 (RFC 6347 inherits TLS's limit).
const maxRecordPlaintext = 16384

// Cipher suite IDs supported by this package.
const (
	TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256       uint16 = 0xc02b
	TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384       uint16 = 0xc02c
	TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256         uint16 = 0xc02f
	TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384         uint16 = 0xc030
	TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256 uint16 = 0xcca9
	TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256   uint16 = 0xcca8
)

type cipherSuite struct {
	id       uint16
	name     string
	ecdsa    bool // ECDSA/EdDSA certificates; otherwise RSA
	keyLen   int
	ivLen    int // fixed IV bytes from the key block
	explicit bool
	hash     func() hash.Hash
	aead     func(key []byte) (cipher.AEAD, error)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

var cipherSuites = []*cipherSuite{
	{TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", true, 16, 4, true, sha256.New, newGCM},
	{TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", false, 16, 4, true, sha256.New, newGCM},
	{TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256, "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256", true, 32, 12, false, sha256.New, chacha20poly1305.New},
	{TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256, "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256", false, 32, 12, false, sha256.New, chacha20poly1305.New},
	{TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", true, 32, 4, true, sha512.New384, newGCM},
	{TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384, "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", false, 32, 4, true, sha512.New384, newGCM},
}

func suiteByID(id uint16) *cipherSuite {
	for _, s := range cipherSuites {
		if s.id == id {
			return s
		}
	}
	return nil
}

// CipherSuiteName returns the standard name of a supported suite.
func CipherSuiteName(id uint16) string {
	if s := suiteByID(id); s != nil {
		return s.name
	}
	return "unknown"
}

// cipherState protects records of one direction in one epoch.
type cipherState struct {
	aead     cipher.AEAD
	iv       []byte
	explicit bool
}

func newCipherState(s *cipherSuite, key, iv []byte) (*cipherState, error) {
	a, err := s.aead(key)
	if err != nil {
		return nil, err
	}
	return &cipherState{aead: a, iv: append([]byte(nil), iv...), explicit: s.explicit}, nil
}

// nonce builds the per-record nonce from epoch and sequence number.
func (c *cipherState) nonce(epochSeq uint64) []byte {
	n := make([]byte, 12)
	if c.explicit {
		copy(n, c.iv[:4])
		binary.BigEndian.PutUint64(n[4:], epochSeq)
		return n
	}
	copy(n, c.iv)
	var s [8]byte
	binary.BigEndian.PutUint64(s[:], epochSeq)
	for i := 0; i < 8; i++ {
		n[4+i] ^= s[i]
	}
	return n
}

func additionalData(epochSeq uint64, typ byte, version uint16, n int) []byte {
	ad := make([]byte, 13)
	binary.BigEndian.PutUint64(ad, epochSeq)
	ad[8] = typ
	binary.BigEndian.PutUint16(ad[9:], version)
	binary.BigEndian.PutUint16(ad[11:], uint16(n))
	return ad
}

// seal appends the protected payload of a record to dst.
func (c *cipherState) seal(dst []byte, epochSeq uint64, typ byte, plaintext []byte) []byte {
	nonce := c.nonce(epochSeq)
	if c.explicit {
		dst = append(dst, nonce[4:]...)
	}
	return c.aead.Seal(dst, nonce, plaintext, additionalData(epochSeq, typ, versionDTLS12, len(plaintext)))
}

var errDecrypt = errors.New("dtls: record authentication failed")

func (c *cipherState) open(epochSeq uint64, typ byte, version uint16, payload []byte) ([]byte, error) {
	nonce := c.nonce(epochSeq)
	if c.explicit {
		if len(payload) < 8 {
			return nil, errDecrypt
		}
		copy(nonce[4:], payload[:8])
		payload = payload[8:]
	}
	n := len(payload) - c.aead.Overhead()
	if n < 0 {
		return nil, errDecrypt
	}
	pt, err := c.aead.Open(nil, nonce, payload, additionalData(epochSeq, typ, version, n))
	if err != nil {
		return nil, errDecrypt
	}
	return pt, nil
}

func (c *cipherState) overhead() int {
	if c == nil {
		return 0
	}
	n := c.aead.Overhead()
	if c.explicit {
		n += 8
	}
	return n
}

// replayWindow is the anti-replay sliding window of RFC 6347 section
// 4.1.2.6, 64 records wide.
type replayWindow struct {
	top    uint64 // highest sequence number accepted
	bitmap uint64 // bit i set: top-i seen
	any    bool
}

func (w *replayWindow) check(seq uint64) bool {
	if !w.any || seq > w.top {
		return true
	}
	d := w.top - seq
	if d >= 64 {
		return false
	}
	return w.bitmap&(1<<d) == 0
}

// accept marks seq as received; call only after authentication.
func (w *replayWindow) accept(seq uint64) {
	if !w.any {
		w.any, w.top, w.bitmap = true, seq, 1
		return
	}
	if seq > w.top {
		d := seq - w.top
		if d >= 64 {
			w.bitmap = 1
		} else {
			w.bitmap = w.bitmap<<d | 1
		}
		w.top = seq
		return
	}
	w.bitmap |= 1 << (w.top - seq)
}

type recordHeader struct {
	typ     byte
	version uint16
	epoch   uint16
	seq     uint64 // 48 bits
	length  int
}

func parseRecordHeader(b []byte) (recordHeader, bool) {
	if len(b) < recordHeaderLen {
		return recordHeader{}, false
	}
	h := recordHeader{
		typ:     b[0],
		version: binary.BigEndian.Uint16(b[1:]),
		epoch:   binary.BigEndian.Uint16(b[3:]),
		seq:     binary.BigEndian.Uint64(b[3:11]) & (1<<48 - 1),
		length:  int(binary.BigEndian.Uint16(b[11:])),
	}
	return h, true
}

func appendRecordHeader(b []byte, typ byte, version uint16, epoch uint16, seq uint64, n int) []byte {
	b = append(b, typ)
	b = binary.BigEndian.AppendUint16(b, version)
	b = binary.BigEndian.AppendUint64(b, uint64(epoch)<<48|seq&(1<<48-1))
	return binary.BigEndian.AppendUint16(b, uint16(n))
}
