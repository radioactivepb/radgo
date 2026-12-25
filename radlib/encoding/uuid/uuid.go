// Package uuid generates, parses and formats UUIDs (RFC 9562): random
// version 4, time-ordered version 7 and name-based version 5 (SHA-1).
//
//	id := uuid.NewV7()                 // a new note or message id, sorts by creation time
//	s := id.String()                   // "01890a5d-ac96-774b-bcce-b302099a8057"
//	back, err := uuid.Parse(s)         // also urn:uuid:..., {...} and 32 bare hex digits
//	doc := uuid.NewV5(uuid.NamespaceURL(), []byte("https://example.com/a")) // same name, same UUID
//
// A UUID is a [16]byte array: it is comparable, can be a map key, and its
// zero value is the Nil UUID. It implements encoding.TextMarshaler and
// encoding.BinaryMarshaler (and their Append and Unmarshal forms), so
// encoding/json and similar encoders write it as its canonical string.
//
// Which version to use:
//
//   - NewV7 for database keys, storage keys and ids that are sorted or
//     indexed: its first 48 bits are the Unix time in milliseconds, so
//     newer ids sort after older ones and B-tree inserts stay local. It
//     shows when the id was made (Time); use NewV4 when that must not
//     leak.
//   - NewV4 for ids that carry no information at all (122 random bits).
//   - NewV5 for an id that must be the same every time it is derived
//     from the same name, such as a stable id for a URL or a file path.
//     It is not secret: anyone who can guess the name can compute it.
//
// Random bits come from crypto/rand. Since Go 1.24 crypto/rand.Read does
// not fail (the program stops if the system's generator is broken), so
// the New functions return no error.
//
// # Ordering of version 7 UUIDs
//
// NewV7 follows RFC 9562 section 6.2, method 3: the 12 bits after the
// version hold the sub-millisecond fraction of the clock, and the 62 bits
// after the variant are random. In one process, whatever the goroutine,
// if one NewV7 call returns before another starts, its UUID is smaller;
// calls that overlap get distinct UUIDs in some order. When the clock has
// not moved past the last UUID's time (fast calls, a coarse clock, or the
// clock set back), the time field is the last one plus one step of
// 1/4096 ms. After the clock is set back the UUIDs therefore run ahead of
// it until it catches up. UUIDs made in different processes or on
// different machines are ordered only by their clocks.
//
// # Parsing
//
// Parse and UnmarshalText accept, with hex digits in either case, the
// canonical form "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx", that form with
// the prefix "urn:uuid:" (prefix in any case) or in braces (Microsoft
// GUID style), and 32 hex digits without hyphens. Anything else, including
// spaces, is an error wrapping ErrInvalid. Input longer than the longest
// form is refused from its length alone, so parsing untrusted input takes
// constant time and memory. Parse does not check the version or variant
// bits: any 128-bit value is a valid UUID, including the Nil and Max
// UUIDs and versions this package does not generate (1, 6, 8, ...). Use
// Version to check them.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// NewV5 is checked against the RFC 9562 Appendix A.4 example and against
// Python 3.13's uuid module for every predefined namespace; NewV7's layout
// is checked against the Appendix A.6 example. In a one-off check (not a
// test), Python's uuid module read back the version, variant and
// millisecond time of NewV7 output and the version and variant of NewV4
// output. The package has no platform-specific code; it has been run only
// on Linux (amd64 and 386).
//
// # The standard library's uuid
//
// Go 1.27 has a uuid package in the standard library. UUID, Nil, Max,
// NewV4, NewV7, Parse, MustParse, Compare, String and the text marshaling
// methods have the same signatures here, so a program that uses only these
// can move to it by changing the import. Its Parse refuses the
// "urn:uuid:" prefix in upper case, which this one accepts, and its errors
// are its own. It has no NewV5 or namespaces, no Version, Time, URN or
// binary marshaling, and no ErrInvalid.
package uuid

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

// A UUID is a 128-bit universally unique identifier, in network byte
// order (RFC 9562 section 4). The zero value is the Nil UUID.
type UUID [16]byte

// Nil returns the Nil UUID of RFC 9562 section 5.9, all bits zero:
// 00000000-0000-0000-0000-000000000000. It is the zero value of UUID.
func Nil() UUID {
	return UUID{}
}

// Max returns the Max UUID of RFC 9562 section 5.10, all bits one:
// ffffffff-ffff-ffff-ffff-ffffffffffff.
func Max() UUID {
	return UUID{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
}

// NamespaceDNS returns the namespace of RFC 9562 section 6.6 for NewV5
// names that are fully qualified domain names.
func NamespaceDNS() UUID { return namespace(0x10) }

// NamespaceURL returns the namespace for names that are URLs.
func NamespaceURL() UUID { return namespace(0x11) }

// NamespaceOID returns the namespace for names that are ISO OIDs in dotted
// form.
func NamespaceOID() UUID { return namespace(0x12) }

// NamespaceX500 returns the namespace for names that are X.500
// distinguished names (DER or text).
func NamespaceX500() UUID { return namespace(0x14) }

// namespace returns 6ba7b8xx-9dad-11d1-80b4-00c04fd430c8, the namespaces
// of RFC 9562, which differ in their fourth byte.
func namespace(b byte) UUID {
	return UUID{0x6b, 0xa7, 0xb8, b, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
}

// ErrInvalid is wrapped by the errors of Parse, MustParse, UnmarshalText
// and UnmarshalBinary when the input is not a UUID.
var ErrInvalid = errors.New("uuid: invalid UUID")

// NewV4 returns a random (version 4) UUID: 122 random bits from
// crypto/rand. It is safe for concurrent use.
func NewV4() UUID {
	var u UUID
	rand.Read(u[:])
	u.setVersion(4)
	return u
}

// now is the clock NewV7 reads; tests replace it.
var now = time.Now

// v7 keeps the time field of the last version 7 UUID, so that the next
// one is greater (see the package doc).
var v7 struct {
	mu   sync.Mutex
	last uint64 // Unix milliseconds << 12 | sub-millisecond fraction in 1/4096 ms
}

// NewV7 returns a time-ordered (version 7) UUID: 48 bits of Unix time in
// milliseconds, 12 bits of sub-millisecond time and 62 random bits from
// crypto/rand. In one process, if one NewV7 call returns before another
// starts, its UUID is smaller (see the package doc). A clock before 1970
// counts as 1970. It is safe for concurrent use.
func NewV7() UUID {
	var u UUID
	rand.Read(u[:])
	t := now()
	var ts uint64
	if ms := t.UnixMilli(); ms > 0 {
		frac := uint64(t.Nanosecond()%1e6) * 4096 / 1e6 // < 4096
		ts = uint64(ms)<<12 | frac
	}
	v7.mu.Lock()
	if ts <= v7.last {
		ts = v7.last + 1
	}
	v7.last = ts
	v7.mu.Unlock()

	ms := ts >> 12
	u[0] = byte(ms >> 40)
	u[1] = byte(ms >> 32)
	u[2] = byte(ms >> 24)
	u[3] = byte(ms >> 16)
	u[4] = byte(ms >> 8)
	u[5] = byte(ms)
	u[6] = byte(ts >> 8 & 0x0f)
	u[7] = byte(ts)
	u.setVersion(7)
	return u
}

// NewV5 returns the name-based (version 5) UUID for name in namespace:
// the first 128 bits of SHA-1(namespace || name) with the version and
// variant set (RFC 9562 section 5.5). The same namespace and name always
// give the same UUID. Text names are hashed as their bytes, normally
// UTF-8; RFC 9562 section 6.5 leaves any canonical form (case, Unicode
// normalization) to the caller.
func NewV5(namespace UUID, name []byte) UUID {
	h := sha1.New()
	h.Write(namespace[:])
	h.Write(name)
	var sum [sha1.Size]byte
	var u UUID
	copy(u[:], h.Sum(sum[:0]))
	u.setVersion(5)
	return u
}

// setVersion sets the version nibble to v and the variant to the RFC
// 9562 variant (binary 10).
func (u *UUID) setVersion(v byte) {
	u[6] = u[6]&0x0f | v<<4
	u[8] = u[8]&0x3f | 0x80
}

// Version returns the version field, the top 4 bits of byte 6 (RFC 9562
// section 4.2): 4, 5 or 7 for the UUIDs this package makes, 0 for Nil
// and 15 for Max. It is only meaningful when the variant bits are the RFC
// 9562 variant (the top two bits of byte 8 are binary 10), as they are
// for every version except Nil and Max.
func (u UUID) Version() int {
	return int(u[6] >> 4)
}

// Time returns the time a version 7 UUID records, to the millisecond, in
// UTC. ok is false, and t the zero Time, for any other version or for a
// UUID without the RFC 9562 variant.
func (u UUID) Time() (t time.Time, ok bool) {
	if u.Version() != 7 || u[8]&0xc0 != 0x80 {
		return time.Time{}, false
	}
	var b [8]byte
	copy(b[2:], u[:6])
	return time.UnixMilli(int64(binary.BigEndian.Uint64(b[:]))).UTC(), true
}

// Compare returns -1, 0 or +1 as u is less than, equal to or greater than
// v, comparing the bytes in order. For version 7 UUIDs this is the order
// of their times. It fits slices.SortFunc and slices.BinarySearchFunc.
func (u UUID) Compare(v UUID) int {
	return bytes.Compare(u[:], v[:])
}

const hexDigits = "0123456789abcdef"

// String returns the canonical form: 36 characters, lower-case hex in
// groups of 8-4-4-4-12 separated by hyphens.
func (u UUID) String() string {
	var b [36]byte
	u.encode(b[:])
	return string(b[:])
}

// URN returns the UUID as a URN: "urn:uuid:" followed by the canonical
// form (RFC 9562 section 4).
func (u UUID) URN() string {
	var b [9 + 36]byte
	copy(b[:], "urn:uuid:")
	u.encode(b[9:])
	return string(b[:])
}

// encode writes the canonical form into b, which has length 36.
func (u UUID) encode(b []byte) {
	j := 0
	for i, c := range u {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			b[j] = '-'
			j++
		}
		b[j] = hexDigits[c>>4]
		b[j+1] = hexDigits[c&0x0f]
		j += 2
	}
}

// AppendText appends the canonical form to b. It implements
// encoding.TextAppender and never returns an error.
func (u UUID) AppendText(b []byte) ([]byte, error) {
	b = append(b, make([]byte, 36)...)
	u.encode(b[len(b)-36:])
	return b, nil
}

// MarshalText returns the canonical form. It implements
// encoding.TextMarshaler and never returns an error.
func (u UUID) MarshalText() ([]byte, error) {
	return u.AppendText(make([]byte, 0, 36))
}

// UnmarshalText parses any form Parse accepts. It implements
// encoding.TextUnmarshaler. On error u is unchanged.
func (u *UUID) UnmarshalText(b []byte) error {
	v, ok := parse(b)
	if !ok {
		return invalid(string(b))
	}
	*u = v
	return nil
}

// AppendBinary appends the 16 bytes of u to b. It implements
// encoding.BinaryAppender and never returns an error.
func (u UUID) AppendBinary(b []byte) ([]byte, error) {
	return append(b, u[:]...), nil
}

// MarshalBinary returns the 16 bytes of u. It implements
// encoding.BinaryMarshaler and never returns an error.
func (u UUID) MarshalBinary() ([]byte, error) {
	return u.AppendBinary(make([]byte, 0, 16))
}

// UnmarshalBinary sets u from exactly 16 bytes. It implements
// encoding.BinaryUnmarshaler. Any other length is an error wrapping
// ErrInvalid; on error u is unchanged.
func (u *UUID) UnmarshalBinary(b []byte) error {
	if len(b) != len(u) {
		return fmt.Errorf("%w: %d bytes, want 16", ErrInvalid, len(b))
	}
	copy(u[:], b)
	return nil
}

// Parse parses a UUID in any of the forms described in the package doc.
// The error wraps ErrInvalid.
func Parse(s string) (UUID, error) {
	u, ok := parse(s)
	if !ok {
		return UUID{}, invalid(s)
	}
	return u, nil
}

// MustParse is Parse for literals: it panics if s is not a UUID.
func MustParse(s string) UUID {
	u, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// invalid returns the error for input b, quoting at most its first 64
// bytes.
func invalid(b string) error {
	const max = 64
	if len(b) > max {
		return fmt.Errorf("%w: %q... (%d bytes)", ErrInvalid, b[:max], len(b))
	}
	return fmt.Errorf("%w: %q", ErrInvalid, b)
}

// parse reads the forms Parse accepts.
func parse[T string | []byte](b T) (u UUID, ok bool) {
	switch len(b) {
	case 32:
		for i := range u {
			hi, ok1 := fromHex(b[2*i])
			lo, ok2 := fromHex(b[2*i+1])
			if !ok1 || !ok2 {
				return UUID{}, false
			}
			u[i] = hi<<4 | lo
		}
		return u, true
	case 36:
	case 38:
		if b[0] != '{' || b[37] != '}' {
			return UUID{}, false
		}
		b = b[1:37]
	case 45:
		if !hasPrefixFold(b, "urn:uuid:") {
			return UUID{}, false
		}
		b = b[9:]
	default:
		return UUID{}, false
	}
	if b[8] != '-' || b[13] != '-' || b[18] != '-' || b[23] != '-' {
		return UUID{}, false
	}
	j := 0
	for i := range u {
		if j == 8 || j == 13 || j == 18 || j == 23 {
			j++
		}
		hi, ok1 := fromHex(b[j])
		lo, ok2 := fromHex(b[j+1])
		if !ok1 || !ok2 {
			return UUID{}, false
		}
		u[i] = hi<<4 | lo
		j += 2
	}
	return u, true
}

// hasPrefixFold reports whether b starts with the lower-case ASCII prefix
// p, ignoring ASCII case in b.
func hasPrefixFold[T string | []byte](b T, p string) bool {
	if len(b) < len(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := b[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != p[i] {
			return false
		}
	}
	return true
}

func fromHex(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
