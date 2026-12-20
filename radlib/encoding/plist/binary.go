package plist

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// appleEpoch is the reference date of binary plist dates.
var appleEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

type binEncoder struct {
	objs    [][]byte // encoded objects, refs filled in later
	refSize int
	strings map[string]int // dedupe of strings and keys
}

func encodeBinary(v any) ([]byte, error) {
	n := countObjects(v)
	e := &binEncoder{strings: map[string]int{}}
	switch {
	case n < 1<<8:
		e.refSize = 1
	case n < 1<<16:
		e.refSize = 2
	default:
		e.refSize = 4
	}
	top, err := e.add(v)
	if err != nil {
		return nil, err
	}
	out := []byte("bplist00")
	offsets := make([]uint64, len(e.objs))
	for i, o := range e.objs {
		offsets[i] = uint64(len(out))
		out = append(out, o...)
	}
	tableOff := uint64(len(out))
	offSize := intSize(tableOff)
	for _, o := range offsets {
		out = appendUint(out, o, offSize)
	}
	var trailer [32]byte
	trailer[6] = byte(offSize)
	trailer[7] = byte(e.refSize)
	binary.BigEndian.PutUint64(trailer[8:], uint64(len(e.objs)))
	binary.BigEndian.PutUint64(trailer[16:], uint64(top))
	binary.BigEndian.PutUint64(trailer[24:], tableOff)
	return append(out, trailer[:]...), nil
}

// countObjects bounds the number of objects (before string dedupe).
func countObjects(v any) int {
	switch x := v.(type) {
	case []any:
		n := 1
		for _, e := range x {
			n += countObjects(e)
		}
		return n
	case map[string]any:
		n := 1
		for _, e := range x {
			n += 1 + countObjects(e)
		}
		return n
	}
	return 1
}

func intSize(v uint64) int {
	switch {
	case v < 1<<8:
		return 1
	case v < 1<<16:
		return 2
	case v < 1<<32:
		return 4
	}
	return 8
}

func appendUint(b []byte, v uint64, size int) []byte {
	for i := size - 1; i >= 0; i-- {
		b = append(b, byte(v>>(8*i)))
	}
	return b
}

// marker appends a type marker with a length, using the extended form
// for lengths of 15 and more.
func marker(b []byte, typ byte, n int) []byte {
	if n < 15 {
		return append(b, typ|byte(n))
	}
	b = append(b, typ|0xF)
	return appendInt(b, int64(n))
}

func appendInt(b []byte, n int64) []byte {
	switch {
	case n >= 0 && n < 1<<8:
		return append(b, 0x10, byte(n))
	case n >= 0 && n < 1<<16:
		return appendUint(append(b, 0x11), uint64(n), 2)
	case n >= 0 && n < 1<<32:
		return appendUint(append(b, 0x12), uint64(n), 4)
	}
	return appendUint(append(b, 0x13), uint64(n), 8) // negative: always 8 bytes
}

func (e *binEncoder) add(v any) (int, error) {
	if s, ok := v.(string); ok {
		if i, ok := e.strings[s]; ok {
			return i, nil
		}
	}
	idx := len(e.objs)
	e.objs = append(e.objs, nil)
	var b []byte
	switch x := v.(type) {
	case bool:
		if x {
			b = []byte{0x09}
		} else {
			b = []byte{0x08}
		}
	case int64:
		b = appendInt(nil, x)
	case uint64:
		if x <= math.MaxInt64 {
			b = appendInt(nil, int64(x))
		} else {
			b = appendUint(append(make([]byte, 0, 17), 0x14, 0, 0, 0, 0, 0, 0, 0, 0), x, 8)
		}
	case UID:
		size := intSize(uint64(x))
		b = appendUint([]byte{0x80 | byte(size-1)}, uint64(x), size)
	case float64:
		b = binary.BigEndian.AppendUint64([]byte{0x23}, math.Float64bits(x))
	case time.Time:
		// Not x.Sub(appleEpoch): a Duration saturates 292 years away.
		secs := float64(x.Unix()-appleEpoch.Unix()) + float64(x.Nanosecond())/1e9
		b = binary.BigEndian.AppendUint64([]byte{0x33}, math.Float64bits(secs))
	case []byte:
		b = append(marker(nil, 0x40, len(x)), x...)
	case string:
		ascii := true
		for i := 0; i < len(x); i++ {
			if x[i] >= 0x80 {
				ascii = false
				break
			}
		}
		if ascii {
			b = append(marker(nil, 0x50, len(x)), x...)
		} else {
			u := utf16.Encode([]rune(x))
			b = marker(nil, 0x60, len(u))
			for _, c := range u {
				b = append(b, byte(c>>8), byte(c))
			}
		}
		e.strings[x] = idx
	case []any:
		refs := make([]int, len(x))
		for i, el := range x {
			r, err := e.add(el)
			if err != nil {
				return 0, err
			}
			refs[i] = r
		}
		b = marker(nil, 0xA0, len(x))
		for _, r := range refs {
			b = appendUint(b, uint64(r), e.refSize)
		}
	case map[string]any:
		keys := sortedKeys(x)
		krefs := make([]int, len(keys))
		vrefs := make([]int, len(keys))
		for i, k := range keys {
			r, err := e.add(k)
			if err != nil {
				return 0, err
			}
			krefs[i] = r
		}
		for i, k := range keys {
			r, err := e.add(x[k])
			if err != nil {
				return 0, err
			}
			vrefs[i] = r
		}
		b = marker(nil, 0xD0, len(keys))
		for _, r := range append(krefs, vrefs...) {
			b = appendUint(b, uint64(r), e.refSize)
		}
	default:
		return 0, fmt.Errorf("plist: cannot encode %T", v)
	}
	e.objs[idx] = b
	return idx, nil
}

type binDecoder struct {
	data     []byte
	offsets  []uint64
	refSize  int
	visiting []bool
	budget   int // objects left to produce, against expansion attacks
	bytes    int // data and string bytes left to copy: an array may name one large object many times
}

var errBinary = errors.New("plist: malformed binary property list")

func decodeBinary(data []byte) (any, error) {
	if len(data) < 8+32 {
		return nil, errBinary
	}
	t := data[len(data)-32:]
	offSize, refSize := int(t[6]), int(t[7])
	numObjs := binary.BigEndian.Uint64(t[8:])
	top := binary.BigEndian.Uint64(t[16:])
	tableOff := binary.BigEndian.Uint64(t[24:])
	valid := func(n int) bool { return n == 1 || n == 2 || n == 4 || n == 8 }
	if !valid(offSize) || !valid(refSize) || numObjs == 0 || top >= numObjs ||
		tableOff < 8 || tableOff > uint64(len(data)-32) || numObjs > (uint64(len(data)-32)-tableOff)/uint64(offSize) {
		return nil, errBinary
	}
	d := &binDecoder{data: data[:len(data)-32], refSize: refSize, visiting: make([]bool, numObjs), budget: objectBudget(len(data)), bytes: byteBudget(len(data))}
	d.offsets = make([]uint64, numObjs)
	for i := range d.offsets {
		p := tableOff + uint64(i*offSize)
		var o uint64
		for _, c := range data[p : p+uint64(offSize)] {
			o = o<<8 | uint64(c)
		}
		if o < 8 || o >= tableOff {
			return nil, errBinary
		}
		d.offsets[i] = o
	}
	return d.object(top, 0)
}

// objectBudget and byteBudget scale the decoder's limits with the input
// size without overflowing a 32-bit int (64*n wrapped for n over 32 MB).
func objectBudget(n int) int {
	const max = 1 << 22
	if n >= (max-1024)/64 {
		return max
	}
	return 64*n + 1024
}

func byteBudget(n int) int {
	const max = math.MaxInt32
	if n >= (max-1<<20)/16 {
		return max
	}
	return 16*n + 1<<20
}

func (d *binDecoder) readUint(p uint64, size int) (uint64, bool) {
	if p+uint64(size) > uint64(len(d.data)) {
		return 0, false
	}
	var v uint64
	for _, c := range d.data[p : p+uint64(size)] {
		v = v<<8 | uint64(c)
	}
	return v, true
}

// length reads the count after a marker; p points just past the marker.
func (d *binDecoder) length(low byte, p uint64) (n, next uint64, err error) {
	if low != 0xF {
		return uint64(low), p, nil
	}
	if p >= uint64(len(d.data)) || d.data[p]&0xF0 != 0x10 {
		return 0, 0, errBinary
	}
	size := 1 << (d.data[p] & 0xF)
	if size > 8 {
		return 0, 0, errBinary
	}
	v, ok := d.readUint(p+1, size)
	if !ok || v > uint64(len(d.data)) {
		return 0, 0, errBinary
	}
	return v, p + 1 + uint64(size), nil
}

func (d *binDecoder) object(ref uint64, depth int) (any, error) {
	if ref >= uint64(len(d.offsets)) || depth > maxDepth {
		return nil, errBinary
	}
	if d.budget--; d.budget < 0 {
		return nil, errors.New("plist: too many objects")
	}
	p := d.offsets[ref]
	m := d.data[p]
	typ, low := m&0xF0, m&0x0F
	p++
	switch typ {
	case 0x00:
		switch m {
		case 0x08:
			return false, nil
		case 0x09:
			return true, nil
		}
	case 0x10:
		size := 1 << low
		switch {
		case size <= 8:
			v, ok := d.readUint(p, size)
			if !ok {
				return nil, errBinary
			}
			if size == 8 {
				return int64(v), nil
			}
			return int64(v), nil
		case size == 16:
			hi, ok1 := d.readUint(p, 8)
			lo, ok2 := d.readUint(p+8, 8)
			if !ok1 || !ok2 {
				return nil, errBinary
			}
			if hi == 0 {
				if lo <= math.MaxInt64 {
					return int64(lo), nil
				}
				return lo, nil
			}
			if hi == math.MaxUint64 && lo > math.MaxInt64 {
				return int64(lo), nil
			}
			return nil, errors.New("plist: integer out of range")
		}
	case 0x20:
		switch low {
		case 2:
			v, ok := d.readUint(p, 4)
			if !ok {
				return nil, errBinary
			}
			return float64(math.Float32frombits(uint32(v))), nil
		case 3:
			v, ok := d.readUint(p, 8)
			if !ok {
				return nil, errBinary
			}
			return math.Float64frombits(v), nil
		}
	case 0x30:
		if m == 0x33 {
			v, ok := d.readUint(p, 8)
			if !ok {
				return nil, errBinary
			}
			secs := math.Float64frombits(v)
			if math.IsNaN(secs) || math.Abs(secs) > 1e15 {
				return nil, errBinary
			}
			whole, frac := math.Modf(secs)
			// Not appleEpoch.Add: a Duration overflows 292 years from 2001,
			// and NSDate.distantFuture is the year 4001.
			return time.Unix(appleEpoch.Unix()+int64(whole), int64(frac*1e9)).UTC(), nil
		}
	case 0x40, 0x50, 0x60:
		n, p2, err := d.length(low, p)
		if err != nil {
			return nil, err
		}
		size := n
		if typ == 0x60 {
			size = 2 * n
		}
		if p2+size > uint64(len(d.data)) {
			return nil, errBinary
		}
		raw := d.data[p2 : p2+size]
		if d.bytes -= len(raw); d.bytes < 0 {
			return nil, errors.New("plist: too much data")
		}
		switch typ {
		case 0x40:
			return append([]byte{}, raw...), nil
		case 0x50:
			if !utf8.Valid(raw) {
				// ASCII strings are documented as ASCII; read bytes as
				// Latin-1 if they aren't.
				r := make([]rune, len(raw))
				for i, c := range raw {
					r[i] = rune(c)
				}
				return string(r), nil
			}
			return string(raw), nil
		}
		u := make([]uint16, n)
		for i := range u {
			u[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
		}
		return string(utf16.Decode(u)), nil
	case 0x80:
		v, ok := d.readUint(p, int(low)+1)
		if !ok || low > 7 {
			return nil, errBinary
		}
		return UID(v), nil
	case 0xA0, 0xD0:
		n, p2, err := d.length(low, p)
		if err != nil {
			return nil, err
		}
		count := n
		if typ == 0xD0 {
			count = 2 * n
		}
		if count > uint64(len(d.data)) || p2+count*uint64(d.refSize) > uint64(len(d.data)) {
			return nil, errBinary
		}
		if d.visiting[ref] {
			return nil, errors.New("plist: reference cycle")
		}
		d.visiting[ref] = true
		defer func() { d.visiting[ref] = false }()
		refAt := func(i uint64) uint64 {
			v, _ := d.readUint(p2+i*uint64(d.refSize), d.refSize)
			return v
		}
		if typ == 0xA0 {
			// n is only known to fit the file as references. Objects
			// may overlap, so nested arrays can each claim most of the
			// file: room is made as elements are decoded, and those
			// are counted by the object budget (#420).
			out := make([]any, 0, min(n, 1024))
			for i := uint64(0); i < n; i++ {
				v, err := d.object(refAt(i), depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			return out, nil
		}
		out := make(map[string]any, min(n, 1024))
		for i := uint64(0); i < n; i++ {
			k, err := d.object(refAt(i), depth+1)
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, errors.New("plist: dictionary key is not a string")
			}
			v, err := d.object(refAt(n+i), depth+1)
			if err != nil {
				return nil, err
			}
			out[ks] = v
		}
		return out, nil
	}
	return nil, fmt.Errorf("plist: unknown binary marker %#x", m)
}
