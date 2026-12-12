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

// infoTables lists the tables ReadInfo reads, with how much of each:
// all of name (up to 1 MB), and the parts of the others that Info and
// Parse's checks use.
var infoTables = map[uint32]int64{
	tag("name"): 1 << 20,
	tag("OS/2"): 96,
	tag("head"): 54,
	tag("post"): 32,
	tag("maxp"): 6,
	tag("hhea"): 36,
	tag("CFF "): 0,
	tag("CFF2"): 0,
	tag("glyf"): 0,
	tag("loca"): 0,
	tag("CBLC"): 0,
	tag("EBLC"): 0,
	tag("sbix"): 0,
	tag("bloc"): 0,
}

// ReadInfo reads the names and style of font i in a font file or
// collection, loading only the table directory, the name table and the
// headers of a few others. It also returns the number of fonts in the
// file. This is much cheaper than Parse for scanning many fonts. It
// refuses what Parse refuses for missing or unsupported tables, such as a
// CFF2-only font, so that a font it accepts can be opened (a font whose
// glyph data is corrupt can still fail Parse).
func ReadInfo(r io.ReaderAt, i int) (Info, int, error) {
	f, n, end, err := readDirectory(r, i, infoTables)
	if err != nil {
		return Info{}, n, err
	}
	// Parse refuses a font with a table that starts past the end of the
	// file.
	if end > 0 {
		if _, err := readAt(r, end-1, 1); err != nil {
			return Info{}, n, fmt.Errorf("%w: table out of range", ErrMalformed)
		}
	}
	if err := f.usable(); err != nil {
		return Info{}, n, err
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

// readDirectory reads the table directory of font i in a font file or
// collection and, of the tables in want, the first want[tag] bytes (0:
// none, but the table is recorded as present). It returns the font with
// those tables, the number of fonts in the file and the furthest table
// offset.
func readDirectory(r io.ReaderAt, i int, want map[uint32]int64) (*Font, int, int64, error) {
	hdr, err := readAt(r, 0, 12)
	if err != nil {
		return nil, 0, 0, err
	}
	off, n := 0, 1
	if hdr.u32(0) == tag("ttcf") {
		n = int(hdr.u32(8))
		if n <= 0 || n > 1<<16 {
			return nil, 0, 0, ErrMalformed
		}
		if i < 0 || i >= n {
			return nil, n, 0, fmt.Errorf("sfnt: collection has no font %d", i)
		}
		o, err := readAt(r, int64(12+4*i), 4)
		if err != nil {
			return nil, n, 0, err
		}
		off = int(o.u32(0))
		if hdr, err = readAt(r, int64(off), 12); err != nil {
			return nil, n, 0, err
		}
	} else if i != 0 {
		return nil, 1, 0, fmt.Errorf("sfnt: collection has no font %d", i)
	}
	switch hdr.u32(0) {
	case 0x00010000, tag("true"), tag("OTTO"):
	case tag("wOFF"), tag("wOF2"):
		return nil, n, 0, fmt.Errorf("%w: WOFF must be decoded to sfnt first", ErrUnsupported)
	default:
		return nil, n, 0, ErrNotSfnt
	}
	nt := int(hdr.u16(4))
	if nt == 0 {
		return nil, n, 0, ErrMalformed
	}
	dir, err := readAt(r, int64(off+12), 16*nt)
	if err != nil {
		return nil, n, 0, err
	}
	f := &Font{tables: make(map[uint32]data, 8)}
	var end int64 // the furthest table offset
	for k := 0; k < nt; k++ {
		rec := 16 * k
		t := dir.u32(rec)
		toff, tlen := int64(dir.u32(rec+8)), int64(dir.u32(rec+12))
		end = max(end, toff)
		// Read the wanted tables (for ReadInfo, those Info comes from
		// and the start of those Parse needs, so that it fails where
		// Parse would).
		limit, ok := want[t]
		if !ok {
			continue
		}
		td, err := readTable(r, toff, min(tlen, limit))
		if err != nil {
			return nil, n, 0, fmt.Errorf("%w: table %q", ErrMalformed, tagString(t))
		}
		f.tables[t] = td
	}
	return f, n, end, nil
}

// readTable reads up to n bytes at off: a table that runs past the end of
// the file is cut short, as Parse does.
func readTable(r io.ReaderAt, off, n int64) (data, error) {
	if n < 0 || off < 0 || n > 1<<30 {
		return nil, ErrMalformed
	}
	b := make([]byte, n)
	m, err := r.ReadAt(b, off)
	if err == io.EOF {
		return b[:m], nil
	}
	if err != nil {
		return nil, err
	}
	return b, nil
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
