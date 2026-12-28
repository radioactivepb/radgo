package homekit

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
)

// Session is what SetupTransient and Verify agree on with the accessory:
// the secret that the keys of its connections come from. It is safe for
// concurrent use. Do not copy it. Printing it does not show the secret.
type Session struct {
	secret    []byte
	transient bool

	mu   sync.Mutex
	used map[[2]string]bool // salt and info of the keys that Conns have
}

// Transient reports whether the session is from SetupTransient, so that it
// is encrypted but the accessory is not authenticated.
func (s *Session) Transient() bool { return s.transient }

// Format prints what kind of session it is, for all verbs.
func (s *Session) Format(f fmt.State, _ rune) {
	switch {
	case s == nil:
		_, _ = io.WriteString(f, "homekit.Session(nil)")
	case s.transient:
		_, _ = io.WriteString(f, "homekit.Session(transient)")
	default:
		_, _ = io.WriteString(f, "homekit.Session(verified)")
	}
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
// bufio.Reader.
//
// A session can have one Conn for each Channel, because a second one would
// use the same keys again, which breaks the encryption: for another
// connection, pair or verify again. Conn panics for a key that a Conn of s
// already has, in either direction, and if ch.Write and ch.Read are the
// same.
func (s *Session) Conn(c net.Conn, ch Channel) *Conn {
	s.take(ch)
	return &Conn{c: c, enc: s.aead(ch.Salt, ch.Write), dec: s.aead(ch.Salt, ch.Read)}
}

// take notes that the keys of ch are in use.
func (s *Session) take(ch Channel) {
	if ch.Write == ch.Read {
		panic("homekit: Channel with one key for both directions")
	}
	w, r := [2]string{ch.Salt, ch.Write}, [2]string{ch.Salt, ch.Read}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[w] || s.used[r] {
		panic("homekit: second Conn of a Session for the same Channel")
	}
	if s.used == nil {
		s.used = map[[2]string]bool{}
	}
	s.used[w], s.used[r] = true, true
}

// Conn is an encrypted connection. It is a net.Conn: Read and Write are for
// the plain data, and the other methods are those of the connection
// below. Like other connections it is safe for concurrent use.
//
// After a timeout of Read, reading can go on with a new deadline, and
// nothing is lost. All other errors of Read are final, and so are all of
// Write, also a timeout, as part of a block may be sent. What was changed on
// the way gives an error that matches ErrProtocol.
type Conn struct {
	c net.Conn

	wmu  sync.Mutex
	enc  cipher.AEAD
	sent uint64
	werr error
	out  []byte

	rmu  sync.Mutex
	dec  cipher.AEAD
	got  uint64
	rerr error
	in   []byte // the block that is being read, with its length
	have int    // how much of it is here
	left []byte // decrypted and not read yet; part of in
}

// Close closes the connection below.
func (c *Conn) Close() error { return c.c.Close() }

// LocalAddr is that of the connection below.
func (c *Conn) LocalAddr() net.Addr { return c.c.LocalAddr() }

// RemoteAddr is that of the connection below.
func (c *Conn) RemoteAddr() net.Addr { return c.c.RemoteAddr() }

// SetDeadline sets the deadlines of Read and Write.
func (c *Conn) SetDeadline(t time.Time) error { return c.c.SetDeadline(t) }

// SetReadDeadline sets the deadline of Read.
func (c *Conn) SetReadDeadline(t time.Time) error { return c.c.SetReadDeadline(t) }

// SetWriteDeadline sets the deadline of Write.
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.c.SetWriteDeadline(t) }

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
		sent, err := c.c.Write(c.out)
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
		if c.rerr != nil {
			return 0, c.rerr
		}
		left, err := c.readBlock()
		if err != nil {
			var t net.Error
			if !errors.As(err, &t) || !t.Timeout() {
				c.rerr = err
			}
			return 0, err
		}
		c.left = left
	}
	n := copy(p, c.left)
	c.left = c.left[n:]
	return n, nil
}

// readBlock reads and decrypts a block. After an error it goes on where it
// was.
func (c *Conn) readBlock() ([]byte, error) {
	if err := c.fill(2); err != nil {
		return nil, err
	}
	// Longer blocks than blockSize are not refused: 64 KB do no harm.
	if err := c.fill(2 + int(binary.LittleEndian.Uint16(c.in)) + chacha20poly1305.Overhead); err != nil {
		return nil, err
	}
	size, b := c.in[:2], c.in[2:c.have]
	plain, err := c.dec.Open(b[:0], countNonce(c.got), b, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	c.got++
	c.have = 0
	return plain, nil
}

// fill reads until the first n bytes of a block are in c.in.
func (c *Conn) fill(n int) error {
	if n > len(c.in) {
		c.in = append(make([]byte, 0, n), c.in[:c.have]...)[:n]
	}
	for c.have < n {
		m, err := c.c.Read(c.in[c.have:n])
		c.have += m
		if err != nil && c.have < n {
			if err == io.EOF && c.have > 0 {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
	}
	return nil
}
