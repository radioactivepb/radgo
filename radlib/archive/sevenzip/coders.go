package sevenzip

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"unicode/utf16"
)

// 7zAES: AES-256-CBC with a key derived by iterated SHA-256.

// keyCache remembers the last few derived keys: deriving one takes
// 2^19 SHA-256 rounds with 7-Zip's defaults, and every folder of an
// archive usually shares one salt.
var keyCache struct {
	sync.Mutex
	keys [8]struct {
		id  string
		key []byte
	}
	next int
}

func deriveKey(password string, salt []byte, power int) []byte {
	pw := utf16.Encode([]rune(password))
	pb := make([]byte, 2*len(pw))
	for i, c := range pw {
		binary.LittleEndian.PutUint16(pb[2*i:], c)
	}
	ck := string(salt) + "\x00" + string(rune(power)) + "\x00" + password
	keyCache.Lock()
	for _, e := range keyCache.keys {
		if e.key != nil && e.id == ck {
			keyCache.Unlock()
			return e.key
		}
	}
	keyCache.Unlock()
	key := make([]byte, 32)
	if power == 0x3F {
		copy(key, append(append([]byte{}, salt...), pb...))
	} else {
		h := sha256.New()
		var ctr [8]byte
		block := append(append(append([]byte{}, salt...), pb...), ctr[:]...)
		n := len(block)
		for i := uint64(0); i < 1<<power; i++ {
			binary.LittleEndian.PutUint64(block[n-8:], i)
			h.Write(block)
		}
		key = h.Sum(nil)
	}
	keyCache.Lock()
	keyCache.keys[keyCache.next].id, keyCache.keys[keyCache.next].key = ck, key
	keyCache.next = (keyCache.next + 1) % len(keyCache.keys)
	keyCache.Unlock()
	return key
}

func newAESReader(src io.Reader, props []byte, password string) (io.Reader, error) {
	if len(props) < 1 {
		return nil, ErrFormat
	}
	b0 := props[0]
	power := int(b0 & 0x3F)
	var salt, iv []byte
	if b0&0xC0 != 0 {
		if len(props) < 2 {
			return nil, ErrFormat
		}
		b1 := props[1]
		saltSize := int(b0>>7&1) + int(b1>>4)
		ivSize := int(b0>>6&1) + int(b1&0x0F)
		if len(props) != 2+saltSize+ivSize {
			return nil, ErrFormat
		}
		salt = props[2 : 2+saltSize]
		iv = props[2+saltSize:]
	}
	if power > 24 && power != 0x3F {
		return nil, errors.New("sevenzip: AES key derivation too expensive")
	}
	var ivb [16]byte
	copy(ivb[:], iv)
	b, err := aes.NewCipher(deriveKey(password, salt, power))
	if err != nil {
		return nil, err
	}
	return &cbcReader{r: bufio.NewReaderSize(src, 64<<10), m: cipher.NewCBCDecrypter(b, ivb[:])}, nil
}

type cbcReader struct {
	r   io.Reader
	m   cipher.BlockMode
	buf [4096]byte
	out []byte
	err error
}

func (c *cbcReader) Read(p []byte) (int, error) {
	for len(c.out) == 0 {
		if c.err != nil {
			return 0, c.err
		}
		n, err := io.ReadAtLeast(c.r, c.buf[:], 16)
		n &^= 15
		if err == io.ErrUnexpectedEOF || err == io.EOF {
			err = io.EOF
		}
		c.err = err
		c.m.CryptBlocks(c.buf[:n], c.buf[:n])
		c.out = c.buf[:n]
	}
	n := copy(p, c.out)
	c.out = c.out[n:]
	return n, nil
}

// BCJ2: the x86 branch converter with calls and jumps in separate streams
// and a range coder deciding which E8/E9 bytes were converted.

type bcj2 struct {
	main, call, jump *bufio.Reader
	rc               io.ByteReader
	rng, code        uint32
	probs            [2 + 256]uint16
	prev             byte
	outPos           uint32
	left             uint64
	pend             [4]byte
	npend            int
	err              error
	inited           bool
}

func newBCJ2(in []io.Reader, size uint64) io.Reader {
	z := &bcj2{
		main: bufio.NewReaderSize(in[0], 64<<10),
		call: bufio.NewReader(in[1]),
		jump: bufio.NewReader(in[2]),
		rc:   bufio.NewReader(in[3]),
		left: size,
	}
	for i := range z.probs {
		z.probs[i] = 1024
	}
	return z
}

func (z *bcj2) rcByte() uint32 {
	b, err := z.rc.ReadByte()
	if err != nil && z.err == nil {
		z.err = io.ErrUnexpectedEOF
	}
	return uint32(b)
}

func (z *bcj2) bit(p *uint16) bool {
	bound := (z.rng >> 11) * uint32(*p)
	var b bool
	if z.code < bound {
		z.rng = bound
		*p += (2048 - *p) >> 5
	} else {
		z.rng -= bound
		z.code -= bound
		*p -= *p >> 5
		b = true
	}
	if z.rng < 1<<24 {
		z.rng <<= 8
		z.code = z.code<<8 | z.rcByte()
	}
	return b
}

func isJ(b0, b1 byte) bool { return b1&0xFE == 0xE8 || b0 == 0x0F && b1&0xF0 == 0x80 }

func (z *bcj2) Read(p []byte) (int, error) {
	if !z.inited {
		z.inited = true
		z.rng = 0xFFFFFFFF
		for i := 0; i < 5; i++ {
			z.code = z.code<<8 | z.rcByte()
		}
	}
	n := 0
	for n < len(p) && z.left > 0 {
		if z.npend > 0 {
			p[n] = z.pend[4-z.npend]
			z.npend--
			n++
			z.left--
			z.outPos++
			continue
		}
		if z.err != nil {
			break
		}
		b, err := z.main.ReadByte()
		if err != nil {
			z.err = io.ErrUnexpectedEOF
			break
		}
		p[n] = b
		n++
		z.left--
		z.outPos++
		if !isJ(z.prev, b) {
			z.prev = b
			continue
		}
		var prob *uint16
		switch b {
		case 0xE8:
			prob = &z.probs[z.prev]
		case 0xE9:
			prob = &z.probs[256]
		default:
			prob = &z.probs[257]
		}
		if !z.bit(prob) {
			z.prev = b
			continue
		}
		src := z.call
		if b != 0xE8 {
			src = z.jump
		}
		var v [4]byte
		if _, err := io.ReadFull(src, v[:]); err != nil {
			z.err = io.ErrUnexpectedEOF
			break
		}
		dest := binary.BigEndian.Uint32(v[:]) - (z.outPos + 4)
		binary.LittleEndian.PutUint32(z.pend[:], dest)
		z.npend = 4
		z.prev = byte(dest >> 24)
	}
	if n > 0 {
		return n, nil
	}
	if z.left == 0 {
		return 0, io.EOF
	}
	return 0, z.err
}
