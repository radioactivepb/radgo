// Package iptc reads and writes IPTC-IIM metadata, the record format news
// agencies defined and Photoshop embeds in JPEG and TIFF files: titles,
// captions, keywords, bylines, copyright notices and locations.
//
// IIM data usually sits inside a Photoshop image resource block (a JPEG
// APP13 segment); FromPhotoshop extracts it and ToPhotoshop puts it back.
// Parse decodes the data sets, and Data's methods read text with the
// character set the data declares:
//
//	d, err := iptc.Parse(iim)
//	title := d.Text(iptc.ObjectName)
//	keywords := d.Texts(iptc.Keywords)
//
// Newer software writes the same fields as XMP (image/xmp, the
// Iptc4xmpCore and dc schemas); image/meta merges the two.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package iptc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// A Tag names a data set: its record and number, written "2:25".
type Tag struct{ Record, Number uint8 }

// String returns the tag as "record:number".
func (t Tag) String() string { return strconv.Itoa(int(t.Record)) + ":" + strconv.Itoa(int(t.Number)) }

// Common data sets of the envelope (1) and application (2) records.
var (
	CodedCharacterSet   = Tag{1, 90}
	RecordVersion       = Tag{2, 0}
	ObjectName          = Tag{2, 5} // title
	Urgency             = Tag{2, 10}
	Category            = Tag{2, 15}
	SupplementalCats    = Tag{2, 20}
	Keywords            = Tag{2, 25} // repeatable
	SpecialInstructions = Tag{2, 40}
	DateCreated         = Tag{2, 55} // CCYYMMDD
	TimeCreated         = Tag{2, 60} // HHMMSS±HHMM
	Byline              = Tag{2, 80} // creator, repeatable
	BylineTitle         = Tag{2, 85}
	City                = Tag{2, 90}
	SubLocation         = Tag{2, 92}
	ProvinceState       = Tag{2, 95}
	CountryCode         = Tag{2, 100}
	CountryName         = Tag{2, 101}
	TransmissionRef     = Tag{2, 103}
	Headline            = Tag{2, 105}
	Credit              = Tag{2, 110}
	Source              = Tag{2, 115}
	CopyrightNotice     = Tag{2, 116}
	Contact             = Tag{2, 118}
	Caption             = Tag{2, 120} // description
	Writer              = Tag{2, 122}
)

// A DataSet is one field.
type DataSet struct {
	Tag
	Data []byte
}

// Data is a decoded IIM stream.
type Data struct {
	DataSets []DataSet
}

// ErrFormat reports data that is not IIM or not a Photoshop resource block.
var ErrFormat = errors.New("iptc: invalid data")

// Parse decodes an IIM stream: a sequence of data sets, each 0x1C, record,
// number, a length and the data. Trailing padding (zero bytes) is
// ignored.
func Parse(b []byte) (*Data, error) {
	d := &Data{}
	for len(b) > 0 {
		if b[0] != 0x1C {
			if allZero(b) {
				break
			}
			return nil, ErrFormat
		}
		if len(b) < 5 {
			return nil, ErrFormat
		}
		tag := Tag{b[1], b[2]}
		n := int(binary.BigEndian.Uint16(b[3:5]))
		b = b[5:]
		if n&0x8000 != 0 {
			// Extended length: the low bits count the length bytes.
			k := n & 0x7FFF
			if k == 0 || k > 4 || len(b) < k {
				return nil, ErrFormat
			}
			n = 0
			for _, c := range b[:k] {
				n = n<<8 | int(c)
			}
			b = b[k:]
		}
		if n < 0 || n > len(b) {
			return nil, ErrFormat
		}
		d.DataSets = append(d.DataSets, DataSet{Tag: tag, Data: b[:n:n]})
		b = b[n:]
	}
	return d, nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// UTF8 reports whether the data declares UTF-8 (1:90 is ESC % G).
func (d *Data) UTF8() bool {
	for _, ds := range d.DataSets {
		if ds.Tag == CodedCharacterSet {
			return bytes.Equal(ds.Data, []byte("\x1b%G"))
		}
	}
	return false
}

// decode returns a value as text: UTF-8 when declared or when the bytes
// are valid UTF-8, else Windows-1252 (Latin-1 as software wrote it), as
// the Metadata Working Group recommends.
func (d *Data) decode(b []byte, utf8Declared bool) string {
	if utf8Declared || utf8.Valid(b) {
		return string(bytes.ToValidUTF8(b, []byte("�")))
	}
	return textenc.Windows1252.DecodeString(b)
}

// Text returns the first value of a data set as text, or "".
func (d *Data) Text(t Tag) string {
	for _, ds := range d.DataSets {
		if ds.Tag == t {
			return d.decode(trimNUL(ds.Data), d.UTF8())
		}
	}
	return ""
}

// Texts returns every value of a repeatable data set, such as Keywords or
// Byline, as text.
func (d *Data) Texts(t Tag) []string {
	u := d.UTF8()
	var out []string
	for _, ds := range d.DataSets {
		if ds.Tag == t {
			out = append(out, d.decode(trimNUL(ds.Data), u))
		}
	}
	return out
}

func trimNUL(b []byte) []byte { return bytes.TrimRight(b, "\x00") }

// Set replaces all values of a data set with the given text values (none
// removes it). Text is stored as UTF-8, and Set adds the UTF-8 marker
// (1:90) when it is missing, converting existing Windows-1252 values so
// they keep their meaning.
func (d *Data) Set(t Tag, values ...string) {
	if !d.UTF8() {
		for i, ds := range d.DataSets {
			if ds.Record == 2 && !utf8.Valid(ds.Data) {
				d.DataSets[i].Data = []byte(textenc.Windows1252.DecodeString(ds.Data))
			}
		}
		d.DataSets = slices.DeleteFunc(d.DataSets, func(ds DataSet) bool { return ds.Tag == CodedCharacterSet })
		d.DataSets = slices.Insert(d.DataSets, 0, DataSet{Tag: CodedCharacterSet, Data: []byte("\x1b%G")})
	}
	at := -1
	out := d.DataSets[:0]
	for _, ds := range d.DataSets {
		if ds.Tag == t {
			if at < 0 {
				at = len(out)
			}
			continue
		}
		out = append(out, ds)
	}
	d.DataSets = out
	if at < 0 {
		// Keep data sets in record and number order.
		at = len(d.DataSets)
		for i, ds := range d.DataSets {
			if ds.Record > t.Record || ds.Record == t.Record && ds.Number > t.Number {
				at = i
				break
			}
		}
	}
	var add []DataSet
	for _, v := range values {
		add = append(add, DataSet{Tag: t, Data: []byte(v)})
	}
	d.DataSets = slices.Insert(d.DataSets, at, add...)
}

// Encode returns the IIM stream.
func (d *Data) Encode() []byte {
	var b []byte
	for _, ds := range d.DataSets {
		b = append(b, 0x1C, ds.Record, ds.Number)
		if n := len(ds.Data); n < 0x8000 {
			b = binary.BigEndian.AppendUint16(b, uint16(n))
		} else {
			b = append(b, 0x80, 4)
			b = binary.BigEndian.AppendUint32(b, uint32(n))
		}
		b = append(b, ds.Data...)
	}
	return b
}

// Photoshop image resource IDs.
const (
	ResourceIPTC = 0x0404 // IPTC-IIM data
	ResourceMD5  = 0x0425 // MD5 of the IPTC data, which readers check
)

// A Resource is one entry of a Photoshop image resource block.
type Resource struct {
	ID   uint16
	Name string
	Data []byte
}

// photoshopHeader starts a JPEG APP13 segment's payload.
const photoshopHeader = "Photoshop 3.0\x00"

// ParseResources decodes a Photoshop image resource block, with or
// without the "Photoshop 3.0" header of a JPEG APP13 segment.
func ParseResources(b []byte) ([]Resource, error) {
	b = bytes.TrimPrefix(b, []byte(photoshopHeader))
	var out []Resource
	for len(b) >= 4 {
		switch string(b[:4]) {
		case "8BIM", "MeSa", "PHUT", "AgHg", "DCSR":
		default:
			if allZero(b) {
				return out, nil
			}
			return nil, ErrFormat
		}
		if len(b) < 7 {
			return nil, ErrFormat
		}
		id := binary.BigEndian.Uint16(b[4:6])
		nl := int(b[6])
		pl := 1 + nl
		if pl%2 == 1 {
			pl++
		}
		if len(b) < 6+pl+4 {
			return nil, ErrFormat
		}
		name := string(b[7 : 7+nl])
		b = b[6+pl:]
		size := binary.BigEndian.Uint32(b)
		b = b[4:]
		if uint64(size) > uint64(len(b)) {
			return nil, ErrFormat
		}
		out = append(out, Resource{ID: id, Name: name, Data: b[:size:size]})
		if size%2 == 1 && int(size) < len(b) {
			size++
		}
		b = b[size:]
	}
	return out, nil
}

// EncodeResources returns a Photoshop image resource block, without the
// APP13 header.
func EncodeResources(rs []Resource) []byte {
	var b []byte
	for _, r := range rs {
		b = append(b, "8BIM"...)
		b = binary.BigEndian.AppendUint16(b, r.ID)
		name := r.Name
		if len(name) > 255 {
			name = name[:255]
		}
		b = append(b, byte(len(name)))
		b = append(b, name...)
		if (1+len(name))%2 == 1 {
			b = append(b, 0)
		}
		b = binary.BigEndian.AppendUint32(b, uint32(len(r.Data)))
		b = append(b, r.Data...)
		if len(r.Data)%2 == 1 {
			b = append(b, 0)
		}
	}
	return b
}

// FromPhotoshop returns the IIM stream in a Photoshop image resource
// block (the payload of a JPEG APP13 segment), or nil if it has none.
func FromPhotoshop(b []byte) ([]byte, error) {
	rs, err := ParseResources(b)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.ID == ResourceIPTC {
			return r.Data, nil
		}
	}
	return nil, nil
}

// ToPhotoshop returns a JPEG APP13 payload ("Photoshop 3.0" header and
// resource block) with iim as its IPTC resource, keeping the other
// resources of old (which may be nil) and dropping the stale IPTC digest.
// A nil iim removes the IPTC resource.
func ToPhotoshop(old, iim []byte) ([]byte, error) {
	var rs []Resource
	if len(old) > 0 {
		var err error
		if rs, err = ParseResources(old); err != nil {
			return nil, err
		}
	}
	placed := false
	out := rs[:0]
	for _, r := range rs {
		switch r.ID {
		case ResourceMD5:
			continue
		case ResourceIPTC:
			if iim != nil && !placed {
				r.Data, placed = iim, true
				out = append(out, r)
			}
			continue
		}
		out = append(out, r)
	}
	if iim != nil && !placed {
		out = append(out, Resource{ID: ResourceIPTC, Data: iim})
	}
	return append([]byte(photoshopHeader), EncodeResources(out)...), nil
}
