// Package hpack implements HPACK header compression for HTTP/2 (RFC 7541),
// plus the prefixed-integer and Huffman primitives that QPACK (RFC 9204)
// shares with it.
//
// # Quick start
//
//	enc := hpack.NewEncoder()
//	block := enc.AppendField(nil, hpack.HeaderField{Name: ":method", Value: "GET"}, false)
//	dec := hpack.NewDecoder(4096)
//	fields, err := dec.Decode(block)
//	fmt.Println(fields) // [{:method GET}]
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package hpack

import (
	"errors"
	"fmt"
	"strings"
)

// HeaderField is one name/value pair.
type HeaderField struct {
	Name, Value string
}

// Size is the entry size used for dynamic table accounting (RFC 7541 4.1).
func (f HeaderField) Size() int { return len(f.Name) + len(f.Value) + 32 }

// ErrTruncated means the input ended in the middle of a representation.
var ErrTruncated = errors.New("hpack: truncated input")

// AppendInt appends v as an HPACK prefixed integer. first holds the bits above
// the n-bit prefix of the first byte.
func AppendInt(dst []byte, first byte, n uint, v uint64) []byte {
	max := uint64(1)<<n - 1
	if v < max {
		return append(dst, first|byte(v))
	}
	dst = append(dst, first|byte(max))
	v -= max
	for v >= 128 {
		dst = append(dst, byte(v&0x7f)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// ReadInt decodes an n-bit prefixed integer from p and returns it with the
// remaining bytes.
func ReadInt(p []byte, n uint) (uint64, []byte, error) {
	if len(p) == 0 {
		return 0, p, ErrTruncated
	}
	max := uint64(1)<<n - 1
	v := uint64(p[0]) & max
	p = p[1:]
	if v < max {
		return v, p, nil
	}
	var m uint
	for {
		if len(p) == 0 {
			return 0, p, ErrTruncated
		}
		b := p[0]
		p = p[1:]
		if m > 56 {
			return 0, p, errors.New("hpack: integer overflow")
		}
		v += uint64(b&0x7f) << m
		m += 7
		if b&0x80 == 0 {
			return v, p, nil
		}
	}
}

// HuffmanEncodedLen is the encoded length of s in bytes.
func HuffmanEncodedLen(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n += int(HuffmanCodeLen[s[i]])
	}
	return (n + 7) / 8
}

// AppendHuffman appends the Huffman encoding of s.
func AppendHuffman(dst []byte, s string) []byte {
	var acc uint64
	var bits uint
	for i := 0; i < len(s); i++ {
		c := s[i]
		acc = acc<<HuffmanCodeLen[c] | uint64(HuffmanCodes[c])
		bits += uint(HuffmanCodeLen[c])
		for bits >= 8 {
			bits -= 8
			dst = append(dst, byte(acc>>bits))
		}
	}
	if bits > 0 {
		dst = append(dst, byte(acc<<(8-bits))|byte(0xff>>bits))
	}
	return dst
}

type hnode struct {
	child [2]*hnode
	sym   int // -1 for interior nodes, 256 for EOS
}

var huffRoot = buildHuffTree()

func buildHuffTree() *hnode {
	root := &hnode{sym: -1}
	add := func(code uint32, n uint8, sym int) {
		cur := root
		for i := int(n) - 1; i >= 0; i-- {
			b := (code >> uint(i)) & 1
			if cur.child[b] == nil {
				cur.child[b] = &hnode{sym: -1}
			}
			cur = cur.child[b]
		}
		cur.sym = sym
	}
	for i := 0; i < 256; i++ {
		add(HuffmanCodes[i], HuffmanCodeLen[i], i)
	}
	add(0x3fffffff, 30, 256)
	return root
}

// ErrInvalidHuffman reports a malformed Huffman string.
var ErrInvalidHuffman = errors.New("hpack: invalid Huffman-encoded data")

// HuffmanDecode decodes a Huffman-encoded string.
func HuffmanDecode(p []byte) (string, error) {
	var b strings.Builder
	b.Grow(len(p) * 8 / 5)
	cur := huffRoot
	depth := 0
	ones := true
	for _, by := range p {
		for i := 7; i >= 0; i-- {
			bit := (by >> uint(i)) & 1
			if bit == 0 {
				ones = false
			}
			cur = cur.child[bit]
			depth++
			if cur == nil {
				return "", ErrInvalidHuffman
			}
			if cur.sym >= 0 {
				if cur.sym == 256 {
					return "", ErrInvalidHuffman
				}
				b.WriteByte(byte(cur.sym))
				cur, depth, ones = huffRoot, 0, true
			}
		}
	}
	// padding must be fewer than 8 bits, all ones
	if depth > 7 || !ones {
		return "", ErrInvalidHuffman
	}
	return b.String(), nil
}

// AppendString appends an HPACK string literal with an n-bit length prefix,
// Huffman-coding it when that is shorter. hbit is the Huffman flag bit in the
// first byte; first holds any bits above it.
func AppendString(dst []byte, first, hbit byte, n uint, s string) []byte {
	if hl := HuffmanEncodedLen(s); hl < len(s) {
		dst = AppendInt(dst, first|hbit, n, uint64(hl))
		return AppendHuffman(dst, s)
	}
	dst = AppendInt(dst, first, n, uint64(len(s)))
	return append(dst, s...)
}

// ReadString reads a string literal with an n-bit length prefix; hbit is the
// Huffman flag in the first byte. maxLen bounds the literal's encoded
// length in bytes (a Huffman-coded string decodes to at most 1.6 times
// that); zero or negative means no limit. A longer literal gives an error
// wrapping ErrStringTooLarge.
func ReadString(p []byte, hbit byte, n uint, maxLen int) (string, []byte, error) {
	if len(p) == 0 {
		return "", p, ErrTruncated
	}
	huff := p[0]&hbit != 0
	l, p, err := ReadInt(p, n)
	if err != nil {
		return "", p, err
	}
	if l > uint64(len(p)) {
		return "", p, ErrTruncated
	}
	if maxLen > 0 && l > uint64(maxLen) {
		return "", p, fmt.Errorf("hpack: string of %d bytes exceeds limit: %w", l, ErrStringTooLarge)
	}
	raw := p[:l]
	p = p[l:]
	if !huff {
		return string(raw), p, nil
	}
	s, err := HuffmanDecode(raw)
	return s, p, err
}

// Encoder writes header blocks. It never inserts into the dynamic table, so
// blocks can be decoded in any order; it only refers to the static table.
// An Encoder is for one goroutine at a time.
type Encoder struct {
	pendingSize int // -1 when no size update is due
}

// NewEncoder returns an Encoder.
func NewEncoder() *Encoder { return &Encoder{pendingSize: -1} }

// SetMaxDynamicTableSize announces a dynamic table size of v in the next block.
func (e *Encoder) SetMaxDynamicTableSize(v int) { e.pendingSize = v }

var staticExact, staticName = func() (map[HeaderField]int, map[string]int) {
	ex := map[HeaderField]int{}
	nm := map[string]int{}
	for i, f := range StaticTable {
		if _, ok := ex[f]; !ok {
			ex[f] = i + 1
		}
		if _, ok := nm[f.Name]; !ok {
			nm[f.Name] = i + 1
		}
	}
	return ex, nm
}()

// AppendField appends one header field. sensitive fields are encoded as
// never-indexed literals.
func (e *Encoder) AppendField(dst []byte, f HeaderField, sensitive bool) []byte {
	if e.pendingSize >= 0 {
		dst = AppendInt(dst, 0x20, 5, uint64(e.pendingSize))
		e.pendingSize = -1
	}
	if !sensitive {
		if i, ok := staticExact[f]; ok {
			return AppendInt(dst, 0x80, 7, uint64(i))
		}
	}
	first := byte(0x00) // literal without indexing
	if sensitive {
		first = 0x10
	}
	if i, ok := staticName[f.Name]; ok {
		dst = AppendInt(dst, first, 4, uint64(i))
	} else {
		dst = append(dst, first)
		dst = AppendString(dst, 0, 0x80, 7, f.Name)
	}
	return AppendString(dst, 0, 0x80, 7, f.Value)
}

// Decoder decodes header blocks and keeps the dynamic table between them.
// A Decoder is for one goroutine at a time; set its fields before the
// first Decode.
type Decoder struct {
	// The dynamic table is a ring, so that an insert moves nothing (#525):
	// its n entries start at ring[head], the oldest, and wrap around.
	// len(ring) is zero or a power of two.
	ring    []HeaderField
	head, n int
	size    int // sum of the entries' Size
	maxSize int // current table size limit
	allowed int // limit we advertised (SETTINGS_HEADER_TABLE_SIZE)
	// MaxString bounds each string literal's encoded length, in bytes (a
	// Huffman-coded string decodes to at most 1.6 times that). Zero means
	// DefaultMaxString; a negative value means no limit beyond the block's
	// own length. A longer literal makes Decode fail.
	MaxString int
	// MaxListSize bounds the decoded list, counted as in RFC 7541 4.1
	// (name + value + 32 per field), in bytes. Zero means
	// DefaultMaxListSize; a negative value means no limit, for trusted
	// peers only: a small block of references to one large table entry
	// then decodes to a list many times its size. Past the limit, Decode
	// keeps decoding so the dynamic table stays in sync, drops the rest
	// of the fields and returns ErrListTooLarge with the fields it kept.
	MaxListSize int
}

// DefaultMaxListSize is the decoded header list limit, in bytes counted
// as in RFC 7541 4.1, used when Decoder.MaxListSize is zero (1 MiB, Go's
// net/http default for header bytes).
const DefaultMaxListSize = 1 << 20

// ErrTooLarge is matched (errors.Is) by every limit error of the
// package: ErrStringTooLarge and ErrListTooLarge. Check it to handle any
// hpack limit; check those to tell them apart.
var ErrTooLarge = errors.New("hpack: too large")

// ErrStringTooLarge is wrapped by the error ReadString and Decode return
// for a string literal longer than their limit. It matches ErrTooLarge.
var ErrStringTooLarge error = tooLarge("hpack: string too large")

// DefaultMaxString is the string literal limit, in bytes, used when
// Decoder.MaxString is zero (16 MiB).
const DefaultMaxString = 16 << 20

// ErrListTooLarge is returned by Decode when a block decodes to more than
// MaxListSize. The decoder is still usable. It matches ErrTooLarge.
var ErrListTooLarge error = tooLarge("hpack: header list too large")

// tooLarge is a limit error that matches ErrTooLarge. Its values are
// comparable, so err == ErrListTooLarge still holds.
type tooLarge string

func (e tooLarge) Error() string { return string(e) }
func (tooLarge) Unwrap() error   { return ErrTooLarge }

// NewDecoder returns a Decoder whose table may grow to maxSize bytes.
func NewDecoder(maxSize int) *Decoder {
	return &Decoder{maxSize: maxSize, allowed: maxSize}
}

func (d *Decoder) evict() {
	for d.size > d.maxSize && d.n > 0 {
		d.size -= d.ring[d.head].Size()
		d.ring[d.head] = HeaderField{} // let go of the strings
		d.head = (d.head + 1) & (len(d.ring) - 1)
		d.n--
	}
}

func (d *Decoder) insert(f HeaderField) {
	if d.n == len(d.ring) {
		d.grow()
	}
	d.ring[(d.head+d.n)&(len(d.ring)-1)] = f
	d.n++
	d.size += f.Size()
	// An entry larger than the whole table goes too, which leaves the
	// table empty (RFC 7541 4.4).
	d.evict()
}

// grow doubles the ring and moves the entries to its start, oldest first.
func (d *Decoder) grow() {
	ring := make([]HeaderField, max(8, 2*len(d.ring)))
	k := copy(ring, d.ring[d.head:])
	copy(ring[k:], d.ring[:d.head])
	d.ring, d.head = ring, 0
}

func (d *Decoder) at(i uint64) (HeaderField, error) {
	if i == 0 {
		return HeaderField{}, errors.New("hpack: index 0")
	}
	if i <= uint64(len(StaticTable)) {
		return StaticTable[i-1], nil
	}
	j := i - uint64(len(StaticTable)) - 1 // 0 is the newest entry
	if j >= uint64(d.n) {
		return HeaderField{}, fmt.Errorf("hpack: index %d out of range", i)
	}
	return d.ring[(d.head+d.n-1-int(j))&(len(d.ring)-1)], nil
}

// Decode decodes a complete header block.
func (d *Decoder) Decode(p []byte) ([]HeaderField, error) {
	maxStr := d.MaxString
	if maxStr == 0 {
		maxStr = DefaultMaxString
	}
	// A negative maxStr means no limit: ReadString checks only maxLen > 0.
	maxList := d.MaxListSize
	if maxList == 0 {
		maxList = DefaultMaxListSize
	}
	var out []HeaderField
	listSize, over := 0, false
	emit := func(f HeaderField) {
		if over {
			return
		}
		listSize += f.Size()
		if maxList > 0 && listSize > maxList {
			over = true
			return
		}
		out = append(out, f)
	}
	for len(p) > 0 {
		b := p[0]
		var err error
		switch {
		case b&0x80 != 0: // indexed
			var i uint64
			if i, p, err = ReadInt(p, 7); err != nil {
				return nil, err
			}
			f, err := d.at(i)
			if err != nil {
				return nil, err
			}
			emit(f)
		case b&0xe0 == 0x20: // table size update
			var v uint64
			if v, p, err = ReadInt(p, 5); err != nil {
				return nil, err
			}
			if len(out) > 0 || over {
				// RFC 7541 4.2: only at the beginning of a header block
				return nil, errors.New("hpack: table size update after a header field")
			}
			if v > uint64(d.allowed) {
				return nil, errors.New("hpack: table size update above limit")
			}
			d.maxSize = int(v)
			d.evict()
		default:
			n := uint(4)
			index := false
			if b&0xc0 == 0x40 {
				n, index = 6, true
			}
			var i uint64
			if i, p, err = ReadInt(p, n); err != nil {
				return nil, err
			}
			var f HeaderField
			if i == 0 {
				if f.Name, p, err = ReadString(p, 0x80, 7, maxStr); err != nil {
					return nil, err
				}
			} else {
				nf, err := d.at(i)
				if err != nil {
					return nil, err
				}
				f.Name = nf.Name
			}
			if f.Value, p, err = ReadString(p, 0x80, 7, maxStr); err != nil {
				return nil, err
			}
			if index {
				d.insert(f)
			}
			emit(f)
		}
	}
	if over {
		return out, ErrListTooLarge
	}
	return out, nil
}
