package sfnt

import (
	"fmt"
	"io"
)

// Info describes a font without loading its glyphs.
type Info struct {
	Family    string // typographic family, else the legacy family name
	Subfamily string // style name, such as "Bold Italic"
	FullName  string
	PSName    string // PostScript name
	Style     Style
	CFF       bool // outlines are CFF rather than glyf
}

// maxInfoTable caps the size of each table ReadInfo loads.
const maxInfoTable = 1 << 20

// ReadInfo reads the names and style of font i in a font file or
// collection, loading only the table directory and the name, OS/2, head
// and post tables. It also returns the number of fonts in the file. This
// is much cheaper than Parse for scanning many fonts.
func ReadInfo(r io.ReaderAt, i int) (Info, int, error) {
	hdr, err := readAt(r, 0, 12)
	if err != nil {
		return Info{}, 0, err
	}
	off, n := 0, 1
	if hdr.u32(0) == tag("ttcf") {
		n = int(hdr.u32(8))
		if n <= 0 || n > 1<<16 {
			return Info{}, 0, ErrMalformed
		}
		if i < 0 || i >= n {
			return Info{}, n, fmt.Errorf("sfnt: collection has no font %d", i)
		}
		o, err := readAt(r, int64(12+4*i), 4)
		if err != nil {
			return Info{}, n, err
		}
		off = int(o.u32(0))
		if hdr, err = readAt(r, int64(off), 12); err != nil {
			return Info{}, n, err
		}
	} else if i != 0 {
		return Info{}, 1, fmt.Errorf("sfnt: collection has no font %d", i)
	}
	switch hdr.u32(0) {
	case 0x00010000, tag("true"), tag("OTTO"):
	case tag("wOFF"), tag("wOF2"):
		return Info{}, n, fmt.Errorf("%w: WOFF must be decoded to sfnt first", ErrUnsupported)
	default:
		return Info{}, n, ErrNotSfnt
	}
	nt := int(hdr.u16(4))
	dir, err := readAt(r, int64(off+12), 16*nt)
	if err != nil {
		return Info{}, n, err
	}
	f := &Font{tables: make(map[uint32]data, 4)}
	for k := 0; k < nt; k++ {
		rec := 16 * k
		t := dir.u32(rec)
		switch t {
		case tag("name"), tag("OS/2"), tag("head"), tag("post"):
		case tag("CFF "), tag("CFF2"):
			f.tables[t] = data{}
			continue
		default:
			continue
		}
		toff, tlen := int64(dir.u32(rec+8)), int(dir.u32(rec+12))
		if tlen > maxInfoTable {
			tlen = maxInfoTable
		}
		td, err := readAt(r, toff, tlen)
		if err != nil {
			return Info{}, n, fmt.Errorf("%w: table %q", ErrMalformed, tagString(t))
		}
		f.tables[t] = td
	}
	if head := f.tables[tag("head")]; len(head) >= 54 {
		f.macStyle = head.u16(44)
	}
	f.os2 = f.tables[tag("OS/2")]
	f.post = f.tables[tag("post")]
	_, cff := f.tables[tag("CFF ")]
	_, cff2 := f.tables[tag("CFF2")]
	info := Info{
		Family:    f.Name(NameTypographicFamily),
		Subfamily: f.Name(NameTypographicSubfam),
		FullName:  f.Name(NameFull),
		PSName:    f.Name(NamePostScript),
		Style:     f.Style(),
		CFF:       cff || cff2,
	}
	if info.Family == "" {
		info.Family = f.Name(NameFamily)
	}
	if info.Subfamily == "" {
		info.Subfamily = f.Name(NameSubfamily)
	}
	return info, n, nil
}

func readAt(r io.ReaderAt, off int64, n int) (data, error) {
	if n < 0 || off < 0 {
		return nil, ErrMalformed
	}
	b := make([]byte, n)
	if _, err := r.ReadAt(b, off); err != nil {
		if err == io.EOF {
			return nil, ErrMalformed
		}
		return nil, err
	}
	return b, nil
}
