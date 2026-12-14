// Package stun encodes and decodes STUN messages (RFC 8489) and provides a
// small Binding client. It covers the attributes ICE (RFC 8445) and TURN
// (RFC 8656) need: XOR-MAPPED-ADDRESS, USERNAME, MESSAGE-INTEGRITY and
// MESSAGE-INTEGRITY-SHA256, FINGERPRINT, ERROR-CODE, REALM, NONCE,
// PRIORITY, USE-CANDIDATE, ICE-CONTROLLED/CONTROLLING and the TURN
// attributes.
//
// Messages are built with a Builder and parsed with Parse. Parsed messages
// keep a reference to their input; Clone copies it.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against the RFC 5769 vectors.
package stun

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"net/netip"
)

// MagicCookie is the fixed value in bytes 4-8 of every STUN message.
const MagicCookie = 0x2112A442

// HeaderSize is the size of the STUN message header.
const HeaderSize = 20

// Method is a STUN method.
type Method uint16

// Methods (RFC 8489, RFC 8656).
const (
	MethodBinding          Method = 0x001
	MethodAllocate         Method = 0x003
	MethodRefresh          Method = 0x004
	MethodSend             Method = 0x006
	MethodData             Method = 0x007
	MethodCreatePermission Method = 0x008
	MethodChannelBind      Method = 0x009
)

// String returns the Method as readable text.
func (m Method) String() string {
	switch m {
	case MethodBinding:
		return "Binding"
	case MethodAllocate:
		return "Allocate"
	case MethodRefresh:
		return "Refresh"
	case MethodSend:
		return "Send"
	case MethodData:
		return "Data"
	case MethodCreatePermission:
		return "CreatePermission"
	case MethodChannelBind:
		return "ChannelBind"
	}
	return fmt.Sprintf("Method(0x%03x)", uint16(m))
}

// Class is a STUN message class.
type Class uint8

// Classes.
const (
	ClassRequest    Class = 0
	ClassIndication Class = 1
	ClassSuccess    Class = 2
	ClassError      Class = 3
)

// String returns the Class as readable text.
func (c Class) String() string {
	switch c {
	case ClassRequest:
		return "request"
	case ClassIndication:
		return "indication"
	case ClassSuccess:
		return "success response"
	case ClassError:
		return "error response"
	}
	return "class?"
}

// Type is a STUN message type: a method and a class.
type Type struct {
	Method Method
	Class  Class
}

// String returns the Type as readable text.
func (t Type) String() string { return t.Method.String() + " " + t.Class.String() }

// value returns the 14-bit on-the-wire message type.
func (t Type) value() uint16 {
	m := uint16(t.Method) & 0xfff
	c := uint16(t.Class)
	return (m & 0xf) | (m&0x70)<<1 | (m&0xf80)<<2 | (c&1)<<4 | (c&2)<<7
}

func typeFrom(v uint16) Type {
	m := v&0xf | (v>>1)&0x70 | (v>>2)&0xf80
	c := (v>>4)&1 | (v>>7)&2
	return Type{Method(m), Class(c)}
}

// Common message types.
var (
	BindingRequest    = Type{MethodBinding, ClassRequest}
	BindingSuccess    = Type{MethodBinding, ClassSuccess}
	BindingError      = Type{MethodBinding, ClassError}
	BindingIndication = Type{MethodBinding, ClassIndication}
)

// AttrType is a STUN attribute type.
type AttrType uint16

// Attribute types.
const (
	AttrMappedAddress          AttrType = 0x0001
	AttrUsername               AttrType = 0x0006
	AttrMessageIntegrity       AttrType = 0x0008
	AttrErrorCode              AttrType = 0x0009
	AttrUnknownAttributes      AttrType = 0x000A
	AttrChannelNumber          AttrType = 0x000C
	AttrLifetime               AttrType = 0x000D
	AttrXORPeerAddress         AttrType = 0x0012
	AttrData                   AttrType = 0x0013
	AttrRealm                  AttrType = 0x0014
	AttrNonce                  AttrType = 0x0015
	AttrXORRelayedAddress      AttrType = 0x0016
	AttrRequestedAddressFamily AttrType = 0x0017
	AttrEvenPort               AttrType = 0x0018
	AttrRequestedTransport     AttrType = 0x0019
	AttrDontFragment           AttrType = 0x001A
	AttrMessageIntegritySHA256 AttrType = 0x001C
	AttrPasswordAlgorithm      AttrType = 0x001D
	AttrUserhash               AttrType = 0x001E
	AttrXORMappedAddress       AttrType = 0x0020
	AttrReservationToken       AttrType = 0x0022
	AttrPriority               AttrType = 0x0024
	AttrUseCandidate           AttrType = 0x0025
	AttrPasswordAlgorithms     AttrType = 0x8002
	AttrAlternateDomain        AttrType = 0x8003
	AttrSoftware               AttrType = 0x8022
	AttrAlternateServer        AttrType = 0x8023
	AttrFingerprint            AttrType = 0x8028
	AttrICEControlled          AttrType = 0x8029
	AttrICEControlling         AttrType = 0x802A
	AttrResponseOrigin         AttrType = 0x802B
	AttrOtherAddress           AttrType = 0x802C
)

// Required reports whether the attribute is comprehension-required
// (type below 0x8000).
func (t AttrType) Required() bool { return t < 0x8000 }

// Attribute is a raw attribute.
type Attribute struct {
	Type  AttrType
	Value []byte
}

// Message is a parsed STUN message.
type Message struct {
	Type          Type
	TransactionID [12]byte
	Attributes    []Attribute
	// Raw is the whole encoded message.
	Raw []byte
}

// Errors.
var (
	ErrNotSTUN          = errors.New("stun: not a STUN message")
	ErrMalformed        = errors.New("stun: malformed message")
	ErrNoAttribute      = errors.New("stun: attribute not found")
	ErrIntegrity        = errors.New("stun: message integrity check failed")
	ErrFingerprint      = errors.New("stun: fingerprint mismatch")
	ErrAttributeAfterMI = errors.New("stun: attribute after message integrity")
)

// IsMessage reports whether b looks like a STUN message: it has at least a
// header, the first two bits are zero, the magic cookie is present, and the
// length field is a multiple of 4 and fits in b (extra bytes after the
// message are allowed).
func IsMessage(b []byte) bool {
	if len(b) < HeaderSize || b[0]&0xc0 != 0 {
		return false
	}
	if binary.BigEndian.Uint32(b[4:]) != MagicCookie {
		return false
	}
	n := int(binary.BigEndian.Uint16(b[2:]))
	return n%4 == 0 && HeaderSize+n <= len(b)
}

// MessageLength returns the total length of the STUN message at the start
// of b (header included), for framing over streams. It needs 4 bytes.
func MessageLength(b []byte) (int, bool) {
	if len(b) < 4 {
		return 0, false
	}
	return HeaderSize + int(binary.BigEndian.Uint16(b[2:])), true
}

// Parse decodes a STUN message. b must hold exactly one message (trailing
// bytes are an error). The returned message references b.
func Parse(b []byte) (*Message, error) {
	if !IsMessage(b) {
		return nil, ErrNotSTUN
	}
	n := int(binary.BigEndian.Uint16(b[2:]))
	if HeaderSize+n != len(b) {
		return nil, ErrMalformed
	}
	m := &Message{Type: typeFrom(binary.BigEndian.Uint16(b) & 0x3fff), Raw: b}
	copy(m.TransactionID[:], b[8:20])
	p := b[HeaderSize:]
	for len(p) > 0 {
		if len(p) < 4 {
			return nil, ErrMalformed
		}
		t := AttrType(binary.BigEndian.Uint16(p))
		l := int(binary.BigEndian.Uint16(p[2:]))
		pl := (l + 3) &^ 3
		if 4+pl > len(p) {
			return nil, ErrMalformed
		}
		m.Attributes = append(m.Attributes, Attribute{t, p[4 : 4+l : 4+l]})
		p = p[4+pl:]
	}
	return m, nil
}

// Clone returns a deep copy of m that does not share memory with the input.
func (m *Message) Clone() *Message {
	raw := append([]byte(nil), m.Raw...)
	c, err := Parse(raw)
	if err != nil {
		// m came from Parse or a Builder, so this cannot fail.
		panic(err)
	}
	return c
}

// Get returns the value of the first attribute of type t.
func (m *Message) Get(t AttrType) ([]byte, bool) {
	for _, a := range m.Attributes {
		if a.Type == t {
			return a.Value, true
		}
	}
	return nil, false
}

// Has reports whether m has an attribute of type t.
func (m *Message) Has(t AttrType) bool {
	_, ok := m.Get(t)
	return ok
}

// String returns the attribute value as a string.
func (m *Message) String(t AttrType) (string, bool) {
	v, ok := m.Get(t)
	return string(v), ok
}

// Uint32 returns a 32-bit attribute such as PRIORITY or LIFETIME.
func (m *Message) Uint32(t AttrType) (uint32, error) {
	v, ok := m.Get(t)
	if !ok {
		return 0, ErrNoAttribute
	}
	if len(v) != 4 {
		return 0, ErrMalformed
	}
	return binary.BigEndian.Uint32(v), nil
}

// Uint64 returns a 64-bit attribute such as ICE-CONTROLLING.
func (m *Message) Uint64(t AttrType) (uint64, error) {
	v, ok := m.Get(t)
	if !ok {
		return 0, ErrNoAttribute
	}
	if len(v) != 8 {
		return 0, ErrMalformed
	}
	return binary.BigEndian.Uint64(v), nil
}

// XORAddress decodes an XOR-encoded address attribute (XOR-MAPPED-ADDRESS,
// XOR-PEER-ADDRESS, XOR-RELAYED-ADDRESS).
func (m *Message) XORAddress(t AttrType) (netip.AddrPort, error) {
	v, ok := m.Get(t)
	if !ok {
		return netip.AddrPort{}, ErrNoAttribute
	}
	return decodeAddr(v, true, m.TransactionID)
}

// Address decodes a plain address attribute (MAPPED-ADDRESS,
// ALTERNATE-SERVER, RESPONSE-ORIGIN, OTHER-ADDRESS).
func (m *Message) Address(t AttrType) (netip.AddrPort, error) {
	v, ok := m.Get(t)
	if !ok {
		return netip.AddrPort{}, ErrNoAttribute
	}
	return decodeAddr(v, false, m.TransactionID)
}

// MappedAddress returns XOR-MAPPED-ADDRESS, falling back to MAPPED-ADDRESS
// as RFC 8489 section 14.1 allows for old servers.
func (m *Message) MappedAddress() (netip.AddrPort, error) {
	a, err := m.XORAddress(AttrXORMappedAddress)
	if err == ErrNoAttribute {
		return m.Address(AttrMappedAddress)
	}
	return a, err
}

func decodeAddr(v []byte, xor bool, tid [12]byte) (netip.AddrPort, error) {
	if len(v) < 4 {
		return netip.AddrPort{}, ErrMalformed
	}
	port := binary.BigEndian.Uint16(v[2:])
	if xor {
		port ^= MagicCookie >> 16
	}
	var key [16]byte
	binary.BigEndian.PutUint32(key[:], MagicCookie)
	copy(key[4:], tid[:])
	switch v[1] {
	case 1:
		if len(v) != 8 {
			return netip.AddrPort{}, ErrMalformed
		}
		var a [4]byte
		copy(a[:], v[4:])
		if xor {
			for i := range a {
				a[i] ^= key[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom4(a), port), nil
	case 2:
		if len(v) != 20 {
			return netip.AddrPort{}, ErrMalformed
		}
		var a [16]byte
		copy(a[:], v[4:])
		if xor {
			for i := range a {
				a[i] ^= key[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom16(a), port), nil
	}
	return netip.AddrPort{}, ErrMalformed
}

// ErrorCode is the value of an ERROR-CODE attribute.
type ErrorCode struct {
	Code   int
	Reason string
}

// Error returns the error message.
func (e *ErrorCode) Error() string { return fmt.Sprintf("stun: error %d %s", e.Code, e.Reason) }

// Common error codes.
const (
	CodeTryAlternate              = 300
	CodeBadRequest                = 400
	CodeUnauthorized              = 401
	CodeForbidden                 = 403
	CodeUnknownAttribute          = 420
	CodeAllocationMismatch        = 437
	CodeStaleNonce                = 438
	CodeAddressFamilyNotSupp      = 440
	CodeWrongCredentials          = 441
	CodeUnsupportedTransport      = 442
	CodePeerAddressFamilyMismatch = 443
	CodeAllocationQuotaReached    = 486
	CodeRoleConflict              = 487
	CodeServerError               = 500
	CodeInsufficientCapacity      = 508
)

// Error returns the ERROR-CODE attribute.
func (m *Message) Error() (*ErrorCode, error) {
	v, ok := m.Get(AttrErrorCode)
	if !ok {
		return nil, ErrNoAttribute
	}
	if len(v) < 4 {
		return nil, ErrMalformed
	}
	return &ErrorCode{Code: int(v[2]&7)*100 + int(v[3]), Reason: string(v[4:])}, nil
}

// attrOffset returns the byte offset of attribute idx in Raw.
func (m *Message) attrOffset(idx int) int {
	off := HeaderSize
	for i := 0; i < idx; i++ {
		off += 4 + (len(m.Attributes[i].Value)+3)&^3
	}
	return off
}

// CheckIntegrity verifies the first MESSAGE-INTEGRITY or
// MESSAGE-INTEGRITY-SHA256 attribute in the message (whichever comes first,
// not a preference for SHA-256) with key, and returns ErrNoAttribute if
// there is neither. A SHA-256 value may be truncated to 16, 20, ..., 32
// bytes. For short-term credentials the key is the password; for long-term
// credentials use LongTermKey. Attributes after the checked attribute are
// not part of the MAC, as RFC 8489 section 14.5 requires; use Covered to
// see only the protected attributes.
func (m *Message) CheckIntegrity(key []byte) error {
	for i, a := range m.Attributes {
		var mac []byte
		var size int
		switch a.Type {
		case AttrMessageIntegrity:
			if len(a.Value) != 20 {
				return ErrIntegrity
			}
			size = 20
			h := hmac.New(sha1.New, key)
			m.macInput(i, size, h.Write)
			mac = h.Sum(nil)
		case AttrMessageIntegritySHA256:
			if len(a.Value) < 16 || len(a.Value) > 32 || len(a.Value)%4 != 0 {
				return ErrIntegrity
			}
			size = len(a.Value)
			h := hmac.New(sha256.New, key)
			m.macInput(i, size, h.Write)
			mac = h.Sum(nil)[:size]
		default:
			continue
		}
		if subtle.ConstantTimeCompare(mac, a.Value) != 1 {
			return ErrIntegrity
		}
		return nil
	}
	return ErrNoAttribute
}

// macInput feeds the bytes covered by the integrity attribute at index i to
// write: the header with the length adjusted to end after the attribute,
// and the attributes before it.
func (m *Message) macInput(i, size int, write func([]byte) (int, error)) {
	off := m.attrOffset(i)
	var hdr [HeaderSize]byte
	copy(hdr[:], m.Raw[:HeaderSize])
	binary.BigEndian.PutUint16(hdr[2:], uint16(off-HeaderSize+4+size))
	write(hdr[:])
	write(m.Raw[HeaderSize:off])
}

// Covered returns the attributes protected by message integrity: those
// before the first MESSAGE-INTEGRITY(-SHA256). Without one, it returns all.
func (m *Message) Covered() []Attribute {
	for i, a := range m.Attributes {
		if a.Type == AttrMessageIntegrity || a.Type == AttrMessageIntegritySHA256 {
			return m.Attributes[:i]
		}
	}
	return m.Attributes
}

// CheckFingerprint verifies the FINGERPRINT attribute, which must be last.
func (m *Message) CheckFingerprint() error {
	n := len(m.Attributes)
	if n == 0 || m.Attributes[n-1].Type != AttrFingerprint {
		for _, a := range m.Attributes {
			if a.Type == AttrFingerprint {
				return ErrFingerprint
			}
		}
		return ErrNoAttribute
	}
	v := m.Attributes[n-1].Value
	if len(v) != 4 {
		return ErrFingerprint
	}
	off := len(m.Raw) - 8
	if binary.BigEndian.Uint32(v) != crc32.ChecksumIEEE(m.Raw[:off])^fingerprintXOR {
		return ErrFingerprint
	}
	return nil
}

const fingerprintXOR = 0x5354554e

// LongTermKey returns the long-term credential key MD5(username ":" realm
// ":" password) of RFC 8489 section 9.2.2. The inputs should already be
// processed with the OpaqueString profile (RFC 8265); for ASCII
// credentials this is the identity.
func LongTermKey(username, realm, password string) []byte {
	h := md5.Sum([]byte(username + ":" + realm + ":" + password))
	return h[:]
}

// LongTermKeySHA256 is the SHA-256 long-term key used with
// PASSWORD-ALGORITHM SHA-256.
func LongTermKeySHA256(username, realm, password string) []byte {
	h := sha256.Sum256([]byte(username + ":" + realm + ":" + password))
	return h[:]
}

// NewTransactionID returns a random transaction ID.
func NewTransactionID() (id [12]byte) {
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return id
}
