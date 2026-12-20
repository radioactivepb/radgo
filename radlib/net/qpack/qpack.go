// Package qpack encodes and decodes HTTP/3 field sections (RFC 9204) using
// only the static table. Peers are told the dynamic table capacity is 0, so
// conforming encoders never refer to a dynamic table.
//
// # Quick start
//
//	p := qpack.AppendFieldSection(nil, []qpack.HeaderField{
//		{Name: ":status", Value: "200"},
//	})
//	fields, err := qpack.DecodeFieldSection(p, 0)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package qpack

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/net/hpack"
)

// HeaderField is a name/value pair.
type HeaderField = hpack.HeaderField

var (
	staticExact = map[HeaderField]int{}
	staticName  = map[string]int{}
)

func init() {
	for i, f := range StaticTable {
		if _, ok := staticExact[f]; !ok {
			staticExact[f] = i
		}
		if _, ok := staticName[f.Name]; !ok {
			staticName[f.Name] = i
		}
	}
}

// AppendFieldSection encodes fields in order. Names must already be lower case.
func AppendFieldSection(dst []byte, fields []HeaderField) []byte {
	dst = append(dst, 0, 0) // Required Insert Count 0, Delta Base 0
	for _, f := range fields {
		if i, ok := staticExact[f]; ok {
			dst = hpack.AppendInt(dst, 0xc0, 6, uint64(i))
			continue
		}
		if i, ok := staticName[f.Name]; ok {
			dst = hpack.AppendInt(dst, 0x50, 4, uint64(i))
		} else {
			dst = hpack.AppendString(dst, 0x20, 0x08, 3, f.Name)
		}
		dst = hpack.AppendString(dst, 0, 0x80, 7, f.Value)
	}
	return dst
}

// ErrDynamicTable reports a field section that uses the dynamic table.
var ErrDynamicTable = errors.New("qpack: reference to dynamic table")

// DecodeFieldSection decodes a field section encoded without a dynamic table.
// maxString bounds each string literal's encoded length in bytes, as
// hpack.ReadString's maxLen does, except that zero means
// hpack.DefaultMaxString (16 MiB) here (ReadString takes zero as no
// limit); a negative value means no limit. A longer literal gives an
// error wrapping hpack.ErrStringTooLarge (and so hpack.ErrTooLarge). The number of fields is bounded only by
// len(p) (a one-byte static table reference decodes to a field of up to
// about 32 bytes), so callers bound len(p). A section that refers to the
// dynamic table gives ErrDynamicTable.
func DecodeFieldSection(p []byte, maxString int) ([]HeaderField, error) {
	if maxString == 0 {
		maxString = hpack.DefaultMaxString
	}
	ric, p, err := hpack.ReadInt(p, 8)
	if err != nil {
		return nil, err
	}
	if ric != 0 {
		return nil, ErrDynamicTable
	}
	if _, p, err = hpack.ReadInt(p, 7); err != nil {
		return nil, err
	}
	var out []HeaderField
	for len(p) > 0 {
		b := p[0]
		var f HeaderField
		switch {
		case b&0x80 != 0:
			if b&0x40 == 0 {
				return nil, ErrDynamicTable
			}
			var i uint64
			if i, p, err = hpack.ReadInt(p, 6); err != nil {
				return nil, err
			}
			if i >= uint64(len(StaticTable)) {
				return nil, errors.New("qpack: static index out of range")
			}
			f = StaticTable[i]
		case b&0x40 != 0:
			if b&0x10 == 0 {
				return nil, ErrDynamicTable
			}
			var i uint64
			if i, p, err = hpack.ReadInt(p, 4); err != nil {
				return nil, err
			}
			if i >= uint64(len(StaticTable)) {
				return nil, errors.New("qpack: static index out of range")
			}
			f.Name = StaticTable[i].Name
			if f.Value, p, err = hpack.ReadString(p, 0x80, 7, maxString); err != nil {
				return nil, err
			}
		case b&0x20 != 0:
			if f.Name, p, err = hpack.ReadString(p, 0x08, 3, maxString); err != nil {
				return nil, err
			}
			if f.Value, p, err = hpack.ReadString(p, 0x80, 7, maxString); err != nil {
				return nil, err
			}
		default:
			return nil, ErrDynamicTable
		}
		out = append(out, f)
	}
	return out, nil
}
