package msgpack

import (
	"encoding/binary"
	"math"
	"time"
)

// Format bytes of the spec's "Formats" table.
const (
	fNil      = 0xc0
	fNever    = 0xc1
	fFalse    = 0xc2
	fTrue     = 0xc3
	fBin8     = 0xc4
	fBin16    = 0xc5
	fBin32    = 0xc6
	fExt8     = 0xc7
	fExt16    = 0xc8
	fExt32    = 0xc9
	fFloat32  = 0xca
	fFloat64  = 0xcb
	fUint8    = 0xcc
	fUint16   = 0xcd
	fUint32   = 0xce
	fUint64   = 0xcf
	fInt8     = 0xd0
	fInt16    = 0xd1
	fInt32    = 0xd2
	fInt64    = 0xd3
	fFixExt1  = 0xd4
	fFixExt16 = 0xd8
	fStr8     = 0xd9
	fStr16    = 0xda
	fStr32    = 0xdb
	fArray16  = 0xdc
	fArray32  = 0xdd
	fMap16    = 0xde
	fMap32    = 0xdf
)

func appendUint(b []byte, v uint64) []byte {
	switch {
	case v <= 0x7f:
		return append(b, byte(v))
	case v <= math.MaxUint8:
		return append(b, fUint8, byte(v))
	case v <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, fUint16), uint16(v))
	case v <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(append(b, fUint32), uint32(v))
	}
	return binary.BigEndian.AppendUint64(append(b, fUint64), v)
}

func appendInt(b []byte, v int64) []byte {
	switch {
	case v >= 0:
		return appendUint(b, uint64(v))
	case v >= -32:
		return append(b, byte(v))
	case v >= math.MinInt8:
		return append(b, fInt8, byte(v))
	case v >= math.MinInt16:
		return binary.BigEndian.AppendUint16(append(b, fInt16), uint16(v))
	case v >= math.MinInt32:
		return binary.BigEndian.AppendUint32(append(b, fInt32), uint32(v))
	}
	return binary.BigEndian.AppendUint64(append(b, fInt64), uint64(v))
}

func appendFloat32(b []byte, f float32) []byte {
	return binary.BigEndian.AppendUint32(append(b, fFloat32), math.Float32bits(f))
}

func appendFloat64(b []byte, f float64) []byte {
	return binary.BigEndian.AppendUint64(append(b, fFloat64), math.Float64bits(f))
}

// appendStrHeader writes a str header; oldSpec avoids str 8, which old
// readers do not know.
func appendStrHeader(b []byte, n int, oldSpec bool) []byte {
	switch {
	case n <= 31:
		return append(b, 0xa0|byte(n))
	case n <= math.MaxUint8 && !oldSpec:
		return append(b, fStr8, byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, fStr16), uint16(n))
	}
	return binary.BigEndian.AppendUint32(append(b, fStr32), uint32(n))
}

func appendBinHeader(b []byte, n int) []byte {
	switch {
	case n <= math.MaxUint8:
		return append(b, fBin8, byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, fBin16), uint16(n))
	}
	return binary.BigEndian.AppendUint32(append(b, fBin32), uint32(n))
}

func appendArrayHeader(b []byte, n int) []byte {
	switch {
	case n <= 15:
		return append(b, 0x90|byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, fArray16), uint16(n))
	}
	return binary.BigEndian.AppendUint32(append(b, fArray32), uint32(n))
}

func appendMapHeader(b []byte, n int) []byte {
	switch {
	case n <= 15:
		return append(b, 0x80|byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, fMap16), uint16(n))
	}
	return binary.BigEndian.AppendUint32(append(b, fMap32), uint32(n))
}

// appendExt writes an extension in the smallest format that holds data.
func appendExt(b []byte, typ int8, data []byte) []byte {
	switch n := len(data); {
	case n == 1:
		b = append(b, fFixExt1)
	case n == 2:
		b = append(b, fFixExt1+1)
	case n == 4:
		b = append(b, fFixExt1+2)
	case n == 8:
		b = append(b, fFixExt1+3)
	case n == 16:
		b = append(b, fFixExt16)
	case n <= math.MaxUint8:
		b = append(b, fExt8, byte(n))
	case n <= math.MaxUint16:
		b = binary.BigEndian.AppendUint16(append(b, fExt16), uint16(n))
	default:
		b = binary.BigEndian.AppendUint32(append(b, fExt32), uint32(n))
	}
	b = append(b, byte(typ))
	return append(b, data...)
}

// appendTime writes t as the timestamp extension in its smallest layout,
// following the spec's pseudocode.
func appendTime(b []byte, t time.Time) []byte {
	sec, nsec := t.Unix(), int64(t.Nanosecond())
	var data []byte
	switch {
	case sec>>34 == 0 && nsec == 0 && sec <= math.MaxUint32:
		data = binary.BigEndian.AppendUint32(make([]byte, 0, 4), uint32(sec))
	case sec>>34 == 0:
		data = binary.BigEndian.AppendUint64(make([]byte, 0, 8), uint64(nsec)<<34|uint64(sec))
	default:
		data = binary.BigEndian.AppendUint32(make([]byte, 0, 12), uint32(nsec))
		data = binary.BigEndian.AppendUint64(data, uint64(sec))
	}
	return appendExt(b, TimestampType, data)
}

// decodeTime reads a timestamp payload; ok is false for a bad layout or
// nanoseconds of 10^9 or more.
func decodeTime(data []byte) (time.Time, bool) {
	switch len(data) {
	case 4:
		return time.Unix(int64(binary.BigEndian.Uint32(data)), 0).UTC(), true
	case 8:
		v := binary.BigEndian.Uint64(data)
		nsec, sec := int64(v>>34), int64(v&(1<<34-1))
		if nsec >= 1e9 {
			return time.Time{}, false
		}
		return time.Unix(sec, nsec).UTC(), true
	case 12:
		nsec := int64(binary.BigEndian.Uint32(data))
		sec := int64(binary.BigEndian.Uint64(data[4:]))
		if nsec >= 1e9 {
			return time.Time{}, false
		}
		return time.Unix(sec, nsec).UTC(), true
	}
	return time.Time{}, false
}
