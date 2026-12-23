package msgpack

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"unicode/utf8"
)

// kind is the family of an item.
type kind uint8

const (
	kNil kind = iota
	kBool
	kUint
	kInt
	kFloat32
	kFloat64
	kStr
	kBin
	kArray
	kMap
	kExt
	kNever
)

func (k kind) String() string {
	return [...]string{"nil", "bool", "uint", "int", "float32", "float64", "str", "bin", "array", "map", "ext", "never-used byte"}[k]
}

// head describes the item at data[p]: its kind, the length of its header
// (for integers, floats, nil and bool the whole item; for ext including
// the type byte), and n: the element count of an array, the pair count
// of a map, or the payload length of a str, bin or ext. ok is false when
// data ends inside the header.
func head(data []byte, p int) (k kind, hl int, n uint64, ok bool) {
	if p >= len(data) {
		return 0, 0, 0, false
	}
	c := data[p]
	need := func(h int) bool { return p+h <= len(data) }
	be := func(off, size int) uint64 {
		switch size {
		case 1:
			return uint64(data[p+off])
		case 2:
			return uint64(binary.BigEndian.Uint16(data[p+off:]))
		case 4:
			return uint64(binary.BigEndian.Uint32(data[p+off:]))
		}
		return binary.BigEndian.Uint64(data[p+off:])
	}
	switch {
	case c <= 0x7f:
		return kUint, 1, 0, true
	case c <= 0x8f:
		return kMap, 1, uint64(c & 0x0f), true
	case c <= 0x9f:
		return kArray, 1, uint64(c & 0x0f), true
	case c <= 0xbf:
		return kStr, 1, uint64(c & 0x1f), true
	case c >= 0xe0:
		return kInt, 1, 0, true
	}
	switch c {
	case fNil:
		return kNil, 1, 0, true
	case fNever:
		return kNever, 1, 0, true
	case fFalse, fTrue:
		return kBool, 1, 0, true
	case fBin8, fBin16, fBin32:
		size := 1 << (c - fBin8)
		if !need(1 + size) {
			return 0, 0, 0, false
		}
		return kBin, 1 + size, be(1, size), true
	case fExt8, fExt16, fExt32:
		size := 1 << (c - fExt8)
		if !need(2 + size) {
			return 0, 0, 0, false
		}
		return kExt, 2 + size, be(1, size), true
	case fFloat32:
		return kFloat32, 5, 0, need(5)
	case fFloat64:
		return kFloat64, 9, 0, need(9)
	case fUint8, fUint16, fUint32, fUint64:
		h := 1 + 1<<(c-fUint8)
		return kUint, h, 0, need(h)
	case fInt8, fInt16, fInt32, fInt64:
		h := 1 + 1<<(c-fInt8)
		return kInt, h, 0, need(h)
	case fFixExt1, fFixExt1 + 1, fFixExt1 + 2, fFixExt1 + 3, fFixExt16:
		if !need(2) {
			return 0, 0, 0, false
		}
		return kExt, 2, 1 << (c - fFixExt1), true
	case fStr8, fStr16, fStr32:
		size := 1 << (c - fStr8)
		if !need(1 + size) {
			return 0, 0, 0, false
		}
		return kStr, 1 + size, be(1, size), true
	case fArray16, fArray32:
		size := 2 << (c - fArray16)
		if !need(1 + size) {
			return 0, 0, 0, false
		}
		return kArray, 1 + size, be(1, size), true
	case fMap16, fMap32:
		size := 2 << (c - fMap16)
		if !need(1 + size) {
			return 0, 0, 0, false
		}
		return kMap, 1 + size, be(1, size), true
	}
	panic("unreachable")
}

// intValue reads the integer item at data[p] (kUint or kInt): neg tells
// whether it is negative; for a negative value i holds it, otherwise u.
func intValue(data []byte, p int) (u uint64, i int64, neg bool) {
	c := data[p]
	switch {
	case c <= 0x7f:
		return uint64(c), 0, false
	case c >= 0xe0:
		return 0, int64(int8(c)), true
	}
	switch c {
	case fUint8:
		return uint64(data[p+1]), 0, false
	case fUint16:
		return uint64(binary.BigEndian.Uint16(data[p+1:])), 0, false
	case fUint32:
		return uint64(binary.BigEndian.Uint32(data[p+1:])), 0, false
	case fUint64:
		return binary.BigEndian.Uint64(data[p+1:]), 0, false
	case fInt8:
		i = int64(int8(data[p+1]))
	case fInt16:
		i = int64(int16(binary.BigEndian.Uint16(data[p+1:])))
	case fInt32:
		i = int64(int32(binary.BigEndian.Uint32(data[p+1:])))
	case fInt64:
		i = int64(binary.BigEndian.Uint64(data[p+1:]))
	}
	if i >= 0 {
		return uint64(i), 0, false
	}
	return 0, i, true
}

func floatValue(data []byte, p int) float64 {
	if data[p] == fFloat32 {
		return float64(math.Float32frombits(binary.BigEndian.Uint32(data[p+1:])))
	}
	return math.Float64frombits(binary.BigEndian.Uint64(data[p+1:]))
}

// limits are the decoding limits with defaults applied.
type limits struct {
	maxDepth, maxArray, maxMap int
	oldSpec                    bool
}

func (o *DecOptions) limits() limits {
	l := limits{o.MaxDepth, o.MaxArrayElements, o.MaxMapPairs, o.OldSpec}
	if l.maxDepth <= 0 {
		l.maxDepth = DefaultMaxDepth
	}
	if l.maxArray <= 0 {
		l.maxArray = DefaultMaxArrayElements
	}
	if l.maxMap <= 0 {
		l.maxMap = DefaultMaxMapPairs
	}
	return l
}

// scanner checks that a buffer starts with one well-formed item within
// the limits. It can be resumed when the buffer grows, so a stream is
// scanned once however it arrives.
type scanner struct {
	lim   limits
	p     int   // next byte to examine
	stack []int // items still to read per open container; [0] is the top level
}

func newScanner(lim limits) *scanner {
	return &scanner{lim: lim, stack: []int{1}}
}

// errNeedMore is returned by scan when buf ends inside the item and more
// may come.
var errNeedMore = fmt.Errorf("msgpack: need more data")

// scan continues checking buf. It returns the length of the first item
// once complete; errNeedMore when buf ends inside it and atEOF is false;
// ErrUnexpectedEnd when it ends inside it and atEOF is set. For a []byte
// input atEOF is set, and counts larger than the bytes left fail at once.
func (s *scanner) scan(buf []byte, atEOF bool) (int, error) {
	short := func() (int, error) {
		if atEOF {
			return 0, fmt.Errorf("%w: item at offset %d", ErrUnexpectedEnd, s.p)
		}
		return 0, errNeedMore
	}
	for len(s.stack) > 0 {
		at := s.p
		k, hl, n, ok := head(buf, at)
		if !ok {
			return short()
		}
		var payload uint64
		switch k {
		case kNever:
			return 0, &SyntaxError{Offset: at, Msg: "never-used byte 0xc1"}
		case kStr, kBin, kExt:
			payload = n
		case kArray, kMap:
			lim, what := s.lim.maxArray, "array of"
			items := n
			if k == kMap {
				lim, what, items = s.lim.maxMap, "map of", 2*n
			}
			if n > uint64(lim) {
				unit := "elements exceeds MaxArrayElements"
				if k == kMap {
					unit = "pairs exceeds MaxMapPairs"
				}
				return 0, fmt.Errorf("msgpack: %s %d %s (%d) at offset %d: %w", what, n, unit, lim, at, ErrTooLarge)
			}
			// Every item takes at least one byte.
			if atEOF && items > uint64(len(buf)-at-hl) {
				return 0, fmt.Errorf("%w: %s %d declared at offset %d with %d bytes left", ErrUnexpectedEnd, what, n, at, len(buf)-at-hl)
			}
			if len(s.stack) > s.lim.maxDepth {
				return 0, fmt.Errorf("msgpack: at offset %d: %w (MaxDepth %d)", at, ErrTooDeep, s.lim.maxDepth)
			}
		}
		if payload > uint64(len(buf)-at-hl) {
			return short()
		}
		body := buf[at+hl : at+hl+int(payload)]
		switch {
		case k == kStr && !s.lim.oldSpec && !utf8.Valid(body):
			return 0, &SyntaxError{Offset: at, Msg: "invalid UTF-8 in str"}
		case k == kExt && int8(buf[at+hl-1]) == TimestampType:
			if _, ok := decodeTime(body); !ok {
				return 0, &SyntaxError{Offset: at, Msg: "malformed timestamp"}
			}
		}
		s.p = at + hl + int(payload)
		s.stack[len(s.stack)-1]--
		if k == kArray && n > 0 {
			s.stack = append(s.stack, int(n))
		} else if k == kMap && n > 0 {
			s.stack = append(s.stack, int(2*n))
		}
		for len(s.stack) > 0 && s.stack[len(s.stack)-1] == 0 {
			s.stack = s.stack[:len(s.stack)-1]
		}
	}
	return s.p, nil
}

// scanItem checks data for one well-formed first item and returns its
// length.
func scanItem(data []byte, lim limits) (int, error) {
	return newScanner(lim).scan(data, true)
}

// skip returns the offset after the well-formed item at data[p].
func skip(data []byte, p int) int {
	left := 1
	for left > 0 {
		k, hl, n, _ := head(data, p)
		left--
		switch k {
		case kStr, kBin, kExt:
			p += hl + int(n)
		case kArray:
			p += hl
			left += int(n)
		case kMap:
			p += hl
			left += 2 * int(n)
		default:
			p += hl
		}
	}
	return p
}

// keyOf returns a canonical form of the well-formed item data[p:end] for
// comparing map keys: integers by value whatever their format, floats by
// the bits of their float64 value, str, bin and ext by kind and bytes;
// arrays and maps by their encoded bytes.
func keyOf(data []byte, p, end int) string {
	k, hl, _, _ := head(data, p)
	switch k {
	case kUint, kInt:
		u, i, neg := intValue(data, p)
		if neg {
			return fmt.Sprint("i", i)
		}
		return fmt.Sprint("i", u)
	case kFloat32, kFloat64:
		return fmt.Sprint("f", math.Float64bits(floatValue(data, p)))
	case kStr:
		return "s" + string(data[p+hl:end])
	case kBin:
		return "b" + string(data[p+hl:end])
	case kExt:
		return "e" + string(data[p+hl-1:end])
	case kBool:
		return fmt.Sprint("t", data[p] == fTrue)
	case kNil:
		return "n"
	}
	return "r" + string(data[p:end])
}

// dupKeyCost is the estimated Go memory, in bytes, of one entry of
// checkDups' per-map set, besides the key's bytes.
const dupKeyCost = 64

// checkDups reports the first map with two equal keys in the well-formed
// item at data[p], whose nesting is within MaxDepth. The sets of keys it
// keeps are charged to d's MaxAlloc while they are live and refunded when
// their map is done.
func (d *decoder) checkDups(data []byte, p int) (int, error) {
	k, hl, n, _ := head(data, p)
	switch k {
	case kArray:
		p += hl
		for range n {
			var err error
			if p, err = d.checkDups(data, p); err != nil {
				return 0, err
			}
		}
		return p, nil
	case kMap:
		at := p
		p += hl
		var seen map[string]bool
		before := d.alloc
		defer func() { d.alloc = before }()
		if n > 1 {
			if err := d.chargeN(uint64(n), dupKeyCost, at); err != nil {
				return 0, err
			}
			seen = make(map[string]bool, n)
		}
		for range n {
			ks := p
			var err error
			if p, err = d.checkDups(data, p); err != nil {
				return 0, err
			}
			if seen != nil {
				key := keyOf(data, ks, p)
				if seen[key] {
					return 0, &SyntaxError{Offset: ks, Msg: "duplicate map key", Err: ErrDuplicateKey}
				}
				if err := d.charge(int64(len(key)), ks); err != nil {
					return 0, err
				}
				seen[key] = true
			}
			if p, err = d.checkDups(data, p); err != nil {
				return 0, err
			}
		}
		return p, nil
	}
	return skip(data, p), nil
}

// streamErr maps the scanner's end-of-input error for a stream.
func streamErr(err error, empty bool) error {
	if err == nil {
		return nil
	}
	if empty {
		return io.EOF
	}
	return io.ErrUnexpectedEOF
}
