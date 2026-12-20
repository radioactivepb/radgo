package ssh

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"io"

	"git.radon.win/radon/radlib-go/v2/crypto/chacha20poly1305"
)

const maxPacket = 256 * 1024

// packetCipher seals and opens binary packets in one direction.
type packetCipher interface {
	writePacket(seq uint32, w io.Writer, payload []byte) error
	readPacket(seq uint32, r io.Reader) ([]byte, error)
}

var errMAC = errors.New("ssh: packet authentication failed")

func padLen(n, block int) int {
	p := block - n%block
	if p < 4 {
		p += block
	}
	return p
}

// plainCipher is the null cipher used before the first NEWKEYS.
type plainCipher struct{}

func (plainCipher) writePacket(_ uint32, w io.Writer, payload []byte) error {
	pl := padLen(5+len(payload), 8)
	p := make([]byte, 5+len(payload)+pl)
	binary.BigEndian.PutUint32(p, uint32(1+len(payload)+pl))
	p[4] = byte(pl)
	copy(p[5:], payload)
	_, err := w.Write(p)
	return err
}

func (plainCipher) readPacket(_ uint32, r io.Reader) ([]byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n < 5 || n > maxPacket {
		return nil, errors.New("ssh: invalid packet length")
	}
	p := make([]byte, n-1)
	if _, err := io.ReadFull(r, p); err != nil {
		return nil, err
	}
	pad := int(h[4])
	if pad > len(p) { // the payload may be empty (RFC 4253 section 6)
		return nil, errors.New("ssh: invalid padding")
	}
	return p[:len(p)-pad], nil
}

type macSpec struct {
	h   func() hash.Hash
	n   int // key length and tag length
	etm bool
}

var macs = map[string]macSpec{
	"hmac-sha2-256-etm@openssh.com": {sha256.New, 32, true},
	"hmac-sha2-512-etm@openssh.com": {sha512.New, 64, true},
	"hmac-sha2-256":                 {sha256.New, 32, false},
	"hmac-sha2-512":                 {sha512.New, 64, false},
	"hmac-sha1":                     {sha1.New, 20, false},
}

// ctrCipher is AES-CTR with an HMAC.
type ctrCipher struct {
	s   cipher.Stream
	mac hash.Hash
	etm bool
}

func newCTR(key, iv, macKey []byte, m macSpec) (packetCipher, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &ctrCipher{s: cipher.NewCTR(b, iv), mac: hmac.New(m.h, macKey), etm: m.etm}, nil
}

func (c *ctrCipher) writePacket(seq uint32, w io.Writer, payload []byte) error {
	var pl int
	if c.etm {
		pl = padLen(1+len(payload), aes.BlockSize)
	} else {
		pl = padLen(5+len(payload), aes.BlockSize)
	}
	n := 5 + len(payload) + pl
	p := make([]byte, n, n+c.mac.Size())
	binary.BigEndian.PutUint32(p, uint32(1+len(payload)+pl))
	p[4] = byte(pl)
	copy(p[5:], payload)
	c.mac.Reset()
	var sb [4]byte
	binary.BigEndian.PutUint32(sb[:], seq)
	c.mac.Write(sb[:])
	if c.etm {
		c.s.XORKeyStream(p[4:], p[4:])
		c.mac.Write(p)
	} else {
		c.mac.Write(p)
		c.s.XORKeyStream(p, p)
	}
	p = c.mac.Sum(p)
	_, err := w.Write(p)
	return err
}

func (c *ctrCipher) readPacket(seq uint32, r io.Reader) ([]byte, error) {
	var sb [4]byte
	binary.BigEndian.PutUint32(sb[:], seq)
	ms := c.mac.Size()
	if c.etm {
		var lb [4]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(lb[:])
		if n < 16 || n > maxPacket || n%aes.BlockSize != 0 {
			return nil, errors.New("ssh: invalid packet length")
		}
		p := make([]byte, int(n)+ms)
		if _, err := io.ReadFull(r, p); err != nil {
			return nil, err
		}
		c.mac.Reset()
		c.mac.Write(sb[:])
		c.mac.Write(lb[:])
		c.mac.Write(p[:n])
		if subtle.ConstantTimeCompare(c.mac.Sum(nil), p[n:]) != 1 {
			return nil, errMAC
		}
		body := p[:n]
		c.s.XORKeyStream(body, body)
		pad := int(body[0])
		if pad+1 > len(body) {
			return nil, errors.New("ssh: invalid padding")
		}
		return body[1 : len(body)-pad], nil
	}
	first := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(r, first); err != nil {
		return nil, err
	}
	c.s.XORKeyStream(first, first)
	n := binary.BigEndian.Uint32(first)
	if n < 12 || n > maxPacket || (n+4)%aes.BlockSize != 0 {
		return nil, errors.New("ssh: invalid packet length")
	}
	p := make([]byte, 4+int(n)+ms)
	copy(p, first)
	if _, err := io.ReadFull(r, p[aes.BlockSize:]); err != nil {
		return nil, err
	}
	c.s.XORKeyStream(p[aes.BlockSize:4+n], p[aes.BlockSize:4+n])
	c.mac.Reset()
	c.mac.Write(sb[:])
	c.mac.Write(p[:4+n])
	if subtle.ConstantTimeCompare(c.mac.Sum(nil), p[4+n:]) != 1 {
		return nil, errMAC
	}
	pad := int(p[4])
	if 5+pad > int(4+n) {
		return nil, errors.New("ssh: invalid padding")
	}
	return p[5 : 4+int(n)-pad], nil
}

// gcmCipher is aes{128,256}-gcm@openssh.com (RFC 5647 as used by OpenSSH).
type gcmCipher struct {
	a  cipher.AEAD
	iv []byte
}

func newGCM(key, iv []byte) (packetCipher, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	return &gcmCipher{a: a, iv: append([]byte(nil), iv[:12]...)}, nil
}

func (c *gcmCipher) inc() {
	for i := 11; i >= 4; i-- {
		c.iv[i]++
		if c.iv[i] != 0 {
			break
		}
	}
}

func (c *gcmCipher) writePacket(_ uint32, w io.Writer, payload []byte) error {
	pl := padLen(1+len(payload), aes.BlockSize)
	n := 1 + len(payload) + pl
	p := make([]byte, 4+n, 4+n+16)
	binary.BigEndian.PutUint32(p, uint32(n))
	p[4] = byte(pl)
	copy(p[5:], payload)
	out := c.a.Seal(p[:4], c.iv, p[4:], p[:4])
	c.inc()
	_, err := w.Write(out)
	return err
}

func (c *gcmCipher) readPacket(_ uint32, r io.Reader) ([]byte, error) {
	var lb [4]byte
	if _, err := io.ReadFull(r, lb[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lb[:])
	if n < 16 || n > maxPacket || n%aes.BlockSize != 0 {
		return nil, errors.New("ssh: invalid packet length")
	}
	p := make([]byte, n+16)
	if _, err := io.ReadFull(r, p); err != nil {
		return nil, err
	}
	body, err := c.a.Open(p[:0], c.iv, p, lb[:])
	if err != nil {
		return nil, errMAC
	}
	c.inc()
	pad := int(body[0])
	if pad+1 > len(body) {
		return nil, errors.New("ssh: invalid padding")
	}
	return body[1 : len(body)-pad], nil
}

// chachaCipher is chacha20-poly1305@openssh.com.
type chachaCipher struct {
	main, hdr []byte
}

func newChaCha(key []byte) (packetCipher, error) {
	return &chachaCipher{main: append([]byte(nil), key[:32]...), hdr: append([]byte(nil), key[32:64]...)}, nil
}

func chachaNonce(seq uint32) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint32(n[8:], seq)
	return n
}

func (c *chachaCipher) polyKey(nonce []byte) *[32]byte {
	var k [32]byte
	chacha20poly1305.XORKeyStream(k[:], k[:], c.main, nonce, 0)
	return &k
}

func (c *chachaCipher) writePacket(seq uint32, w io.Writer, payload []byte) error {
	pl := padLen(1+len(payload), 8)
	n := 1 + len(payload) + pl
	p := make([]byte, 4+n, 4+n+16)
	binary.BigEndian.PutUint32(p, uint32(n))
	p[4] = byte(pl)
	copy(p[5:], payload)
	nonce := chachaNonce(seq)
	chacha20poly1305.XORKeyStream(p[:4], p[:4], c.hdr, nonce, 0)
	chacha20poly1305.XORKeyStream(p[4:], p[4:], c.main, nonce, 1)
	var tag [16]byte
	chacha20poly1305.Poly1305(&tag, p, c.polyKey(nonce))
	_, err := w.Write(append(p, tag[:]...))
	return err
}

func (c *chachaCipher) readPacket(seq uint32, r io.Reader) ([]byte, error) {
	nonce := chachaNonce(seq)
	var lb [4]byte
	if _, err := io.ReadFull(r, lb[:]); err != nil {
		return nil, err
	}
	var plen [4]byte
	chacha20poly1305.XORKeyStream(plen[:], lb[:], c.hdr, nonce, 0)
	n := binary.BigEndian.Uint32(plen[:])
	if n < 8 || n > maxPacket || n%8 != 0 {
		return nil, errors.New("ssh: invalid packet length")
	}
	p := make([]byte, 4+n+16)
	copy(p, lb[:])
	if _, err := io.ReadFull(r, p[4:]); err != nil {
		return nil, err
	}
	var tag [16]byte
	chacha20poly1305.Poly1305(&tag, p[:4+n], c.polyKey(nonce))
	if subtle.ConstantTimeCompare(tag[:], p[4+n:]) != 1 {
		return nil, errMAC
	}
	body := p[4 : 4+n]
	chacha20poly1305.XORKeyStream(body, body, c.main, nonce, 1)
	pad := int(body[0])
	if pad+1 > len(body) {
		return nil, errors.New("ssh: invalid padding")
	}
	return body[1 : len(body)-pad], nil
}

// cipherSpec describes a negotiable cipher.
type cipherSpec struct {
	keyLen, ivLen int
	aead          bool
	make          func(key, iv, macKey []byte, m macSpec) (packetCipher, error)
}

var ciphers = map[string]cipherSpec{
	"chacha20-poly1305@openssh.com": {64, 0, true, func(k, _, _ []byte, _ macSpec) (packetCipher, error) { return newChaCha(k) }},
	"aes128-gcm@openssh.com":        {16, 12, true, func(k, iv, _ []byte, _ macSpec) (packetCipher, error) { return newGCM(k, iv) }},
	"aes256-gcm@openssh.com":        {32, 12, true, func(k, iv, _ []byte, _ macSpec) (packetCipher, error) { return newGCM(k, iv) }},
	"aes128-ctr":                    {16, 16, false, newCTR},
	"aes192-ctr":                    {24, 16, false, newCTR},
	"aes256-ctr":                    {32, 16, false, newCTR},
}

var (
	defaultCiphers = []string{"chacha20-poly1305@openssh.com", "aes128-gcm@openssh.com", "aes256-gcm@openssh.com", "aes128-ctr", "aes192-ctr", "aes256-ctr"}
	defaultMACs    = []string{"hmac-sha2-256-etm@openssh.com", "hmac-sha2-512-etm@openssh.com", "hmac-sha2-256", "hmac-sha2-512", "hmac-sha1"}
)
