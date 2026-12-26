package homekit

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
)

// Session is what SetupTransient and Verify agree on with the accessory:
// the secret that the keys of its connections come from. It is safe for
// concurrent use.
type Session struct {
	secret []byte
}

// Key derives a 32-byte key with HKDF-SHA-512, for uses that Conn does not
// cover. The salt and info are fixed texts of the protocol in question. It
// panics if s is not from SetupTransient or Verify.
func (s *Session) Key(salt, info string) []byte {
	if len(s.secret) == 0 { // anyone could compute the key
		panic("homekit: Session without a secret: it is not from SetupTransient or Verify")
	}
	k, err := hkdf.Key(sha512.New, s.secret, []byte(salt), info, chacha20poly1305.KeySize)
	if err != nil {
		panic(err) // only for lengths that are too large
	}
	return k
}

func (s *Session) aead(salt, info string) cipher.AEAD {
	a, err := chacha20poly1305.New(s.Key(salt, info))
	if err != nil {
		panic(err) // only for a wrong key size
	}
	return a
}

// Channel names the keys of one connection: the salt, and the info texts of
// the keys that this side writes and reads with.
type Channel struct {
	Salt, Write, Read string
}

// The connections of HomeKit and AirPlay. Do not modify them.
var (
	// Control is the connection that the pairing went over, of HomeKit
	// accessories and AirPlay receivers alike.
	Control = Channel{"Control-Salt", "Control-Write-Encryption-Key", "Control-Read-Encryption-Key"}
	// AirPlayEvents is the second connection of an AirPlay 2 receiver, on
	// which it sends the requests. Its keys are named from the receiver's
	// side.
	AirPlayEvents = Channel{"Events-Salt", "Events-Read-Encryption-Key", "Events-Write-Encryption-Key"}
)

// Conn encrypts and decrypts what goes over c from now on. Nothing that
// came after the pairing may have been read from c yet, for example into a
// bufio.Reader. A session can have one Conn for each Channel: a second one
// would use the same keys again, which breaks the encryption.
func (s *Session) Conn(c net.Conn, ch Channel) *Conn {
	return &Conn{Conn: c, enc: s.aead(ch.Salt, ch.Write), dec: s.aead(ch.Salt, ch.Read)}
}

// Conn is an encrypted connection. It is a net.Conn: Read and Write are for
// the plain data, and the other methods are those of the connection
// below. Like other connections it is safe for concurrent use.
//
// An error of Read or Write is final, as part of a block may be gone; after
// a timeout, too, the connection can only be closed. What was changed on
// the way gives an error that matches ErrProtocol.
type Conn struct {
	net.Conn

	wmu  sync.Mutex
	enc  cipher.AEAD
	sent uint64
	werr error
	out  []byte

	rmu  sync.Mutex
	dec  cipher.AEAD
	got  uint64
	rerr error
	left []byte
}

// blockSize is the most that goes into one block. Each is sent as its
// length in two bytes, which is authenticated, the data, and a tag.
const blockSize = 1024

func countNonce(n uint64) []byte {
	b := make([]byte, chacha20poly1305.NonceSize)
	binary.LittleEndian.PutUint64(b[4:], n)
	return b
}

// Write encrypts p and sends it.
func (c *Conn) Write(p []byte) (n int, err error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.werr != nil {
		return 0, c.werr
	}
	for len(p) > 0 {
		// Up to 32 blocks at a time, to need few packets and little memory.
		c.out = c.out[:0]
		size := 0
		for range 32 {
			b := p[:min(len(p), blockSize)]
			if len(b) == 0 {
				break
			}
			head := len(c.out)
			c.out = binary.LittleEndian.AppendUint16(c.out, uint16(len(b)))
			c.out = c.enc.Seal(c.out, countNonce(c.sent), b, c.out[head:head+2])
			c.sent++
			size += len(b)
			p = p[len(b):]
		}
		sent, err := c.Conn.Write(c.out)
		if err == nil && sent < len(c.out) {
			err = io.ErrShortWrite
		}
		if err != nil {
			c.werr = err
			return n, err
		}
		n += size
	}
	return n, nil
}

// Read reads decrypted data. The end of the connection is io.EOF between
// blocks and io.ErrUnexpectedEOF inside one.
func (c *Conn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.left) == 0 {
		if c.rerr == nil {
			c.left, c.rerr = c.readBlock()
		}
		if c.rerr != nil {
			return 0, c.rerr
		}
	}
	n := copy(p, c.left)
	c.left = c.left[n:]
	return n, nil
}

func (c *Conn) readBlock() ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(c.Conn, size[:]); err != nil {
		return nil, err
	}
	// Longer blocks than blockSize are not refused: 64 KB do no harm.
	b := make([]byte, int(binary.LittleEndian.Uint16(size[:]))+chacha20poly1305.Overhead)
	if _, err := io.ReadFull(c.Conn, b); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	plain, err := c.dec.Open(b[:0], countNonce(c.got), b, size[:])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	c.got++
	return plain, nil
}
