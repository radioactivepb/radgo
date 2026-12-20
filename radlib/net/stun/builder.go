package stun

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"net/netip"
)

// Builder assembles a STUN message. Add attributes in order, then call
// Bytes or one of the integrity/fingerprint finishers. The zero Builder is
// not usable; use New.
type Builder struct {
	b []byte
}

// New starts a message of type t with transaction ID tid.
func New(t Type, tid [12]byte) *Builder {
	b := make([]byte, HeaderSize, 128)
	binary.BigEndian.PutUint16(b, t.value())
	binary.BigEndian.PutUint32(b[4:], MagicCookie)
	copy(b[8:], tid[:])
	return &Builder{b: b}
}

// NewRequest starts a request of method m with a fresh transaction ID.
func NewRequest(m Method) *Builder { return New(Type{m, ClassRequest}, NewTransactionID()) }

// NewResponse starts a response to req with the same transaction ID.
func NewResponse(req *Message, c Class) *Builder {
	return New(Type{req.Type.Method, c}, req.TransactionID)
}

func (b *Builder) setLen() {
	binary.BigEndian.PutUint16(b.b[2:], uint16(len(b.b)-HeaderSize))
}

// Add appends a raw attribute, padded to four bytes.
// Lengths are not checked: the caller must keep v within 65535 bytes and
// the message body within 65535 bytes, or the message is malformed.
func (b *Builder) Add(t AttrType, v []byte) *Builder {
	var h [4]byte
	binary.BigEndian.PutUint16(h[:], uint16(t))
	binary.BigEndian.PutUint16(h[2:], uint16(len(v)))
	b.b = append(b.b, h[:]...)
	b.b = append(b.b, v...)
	for len(b.b)%4 != 0 {
		b.b = append(b.b, 0)
	}
	b.setLen()
	return b
}

// AddString appends a string attribute (USERNAME, REALM, NONCE, SOFTWARE).
func (b *Builder) AddString(t AttrType, s string) *Builder { return b.Add(t, []byte(s)) }

// AddUint32 appends a 32-bit attribute.
func (b *Builder) AddUint32(t AttrType, v uint32) *Builder {
	var x [4]byte
	binary.BigEndian.PutUint32(x[:], v)
	return b.Add(t, x[:])
}

// AddUint64 appends a 64-bit attribute.
func (b *Builder) AddUint64(t AttrType, v uint64) *Builder {
	var x [8]byte
	binary.BigEndian.PutUint64(x[:], v)
	return b.Add(t, x[:])
}

// AddFlag appends an empty attribute such as USE-CANDIDATE.
func (b *Builder) AddFlag(t AttrType) *Builder { return b.Add(t, nil) }

// AddAddress appends a plain address attribute.
func (b *Builder) AddAddress(t AttrType, a netip.AddrPort) *Builder {
	return b.Add(t, encodeAddr(a, false, b.tid()))
}

// AddXORAddress appends an XOR-encoded address attribute.
func (b *Builder) AddXORAddress(t AttrType, a netip.AddrPort) *Builder {
	return b.Add(t, encodeAddr(a, true, b.tid()))
}

// AddError appends ERROR-CODE.
func (b *Builder) AddError(code int, reason string) *Builder {
	v := make([]byte, 4, 4+len(reason))
	v[2] = byte(code / 100)
	v[3] = byte(code % 100)
	return b.Add(AttrErrorCode, append(v, reason...))
}

// AddRequestedTransport appends REQUESTED-TRANSPORT (17 is UDP).
func (b *Builder) AddRequestedTransport(proto byte) *Builder {
	return b.Add(AttrRequestedTransport, []byte{proto, 0, 0, 0})
}

// AddChannelNumber appends CHANNEL-NUMBER.
func (b *Builder) AddChannelNumber(n uint16) *Builder {
	return b.Add(AttrChannelNumber, []byte{byte(n >> 8), byte(n), 0, 0})
}

func (b *Builder) tid() (t [12]byte) {
	copy(t[:], b.b[8:20])
	return t
}

func encodeAddr(a netip.AddrPort, xor bool, tid [12]byte) []byte {
	ip := a.Addr().Unmap()
	port := a.Port()
	var key [16]byte
	binary.BigEndian.PutUint32(key[:], MagicCookie)
	copy(key[4:], tid[:])
	if xor {
		port ^= MagicCookie >> 16
	}
	var v []byte
	if ip.Is4() {
		v = make([]byte, 8)
		v[1] = 1
		a4 := ip.As4()
		copy(v[4:], a4[:])
	} else {
		v = make([]byte, 20)
		v[1] = 2
		a16 := ip.As16()
		copy(v[4:], a16[:])
	}
	binary.BigEndian.PutUint16(v[2:], port)
	if xor {
		for i := 4; i < len(v); i++ {
			v[i] ^= key[i-4]
		}
	}
	return v
}

// AddIntegrity appends MESSAGE-INTEGRITY (HMAC-SHA1) computed with key.
func (b *Builder) AddIntegrity(key []byte) *Builder {
	b.b = append(b.b, 0, 0, 0, 0)
	start := len(b.b) - 4
	binary.BigEndian.PutUint16(b.b[start:], uint16(AttrMessageIntegrity))
	binary.BigEndian.PutUint16(b.b[start+2:], 20)
	binary.BigEndian.PutUint16(b.b[2:], uint16(len(b.b)-HeaderSize+20))
	h := hmac.New(sha1.New, key)
	h.Write(b.b[:start])
	b.b = h.Sum(b.b)
	b.setLen()
	return b
}

// AddIntegritySHA256 appends MESSAGE-INTEGRITY-SHA256 (full 32 bytes).
func (b *Builder) AddIntegritySHA256(key []byte) *Builder {
	b.b = append(b.b, 0, 0, 0, 0)
	start := len(b.b) - 4
	binary.BigEndian.PutUint16(b.b[start:], uint16(AttrMessageIntegritySHA256))
	binary.BigEndian.PutUint16(b.b[start+2:], 32)
	binary.BigEndian.PutUint16(b.b[2:], uint16(len(b.b)-HeaderSize+32))
	h := hmac.New(sha256.New, key)
	h.Write(b.b[:start])
	b.b = h.Sum(b.b)
	b.setLen()
	return b
}

// AddFingerprint appends FINGERPRINT. It must be the last attribute.
func (b *Builder) AddFingerprint() *Builder {
	binary.BigEndian.PutUint16(b.b[2:], uint16(len(b.b)-HeaderSize+8))
	crc := crc32.ChecksumIEEE(b.b) ^ fingerprintXOR
	var v [4]byte
	binary.BigEndian.PutUint32(v[:], crc)
	return b.Add(AttrFingerprint, v[:])
}

// Bytes returns the encoded message. The Builder must not be used after.
func (b *Builder) Bytes() []byte { return b.b }

// Message returns the encoded message parsed back.
func (b *Builder) Message() *Message {
	m, err := Parse(b.b)
	if err != nil {
		panic(err)
	}
	return m
}
