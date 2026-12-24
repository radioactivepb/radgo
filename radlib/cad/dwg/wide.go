package dwg

import "errors"

// Versions that Read takes and Write does not make (§3.2.1 p. 19). r2007 is
// here for the differences that later versions share with it: its container
// is another one, and Read does not take it.
const (
	r2007 Version = "AC1021"
	r2010 Version = "AC1024"
	r2013 Version = "AC1027"
	r2018 Version = "AC1032"
)

// Objects and sections of R2007 and later have three streams, one after the
// other: the data, the strings and the handles (§20.1 p. 101, §5.8, §5.9
// pp. 52-53, §6 p. 67).

// splitStrings finds the strings in b, whose handle stream starts at bit
// end. It returns the bit where the data before them ends, and a reader of
// them, or nil if there are none. The last bit before the handles says so;
// before it is the size of the strings, in bits.
func splitStrings(b []byte, end int) (dataEnd int, str *bitReader, err error) {
	bad := errors.New("the strings do not fit")
	if end < 1 || end > len(b)*8 {
		return 0, nil, bad
	}
	end--
	r := &bitReader{b: b, p: end}
	if !r.bit() {
		return end, nil, nil
	}
	short := func() int {
		if end -= 16; end < 0 {
			return 0
		}
		r.p = end
		return int(r.rs())
	}
	size := short()
	if size&0x8000 != 0 {
		size = size&0x7FFF | short()<<15
	}
	if end < 0 || size > end {
		return 0, nil, bad
	}
	return end - size, &bitReader{b: b, p: end - size, end: end}, nil
}

// setStrings makes r, a reader of data, take its strings from the stream
// that splitStrings found.
func (r *bitReader) setStrings(str *bitReader) { r.wide, r.str = true, str }

// wideText reads a TU string from the string stream: BS length, then as many
// 16-bit characters (§2 p. 6). Without a stream every string is empty.
func (r *bitReader) wideText() string {
	s := r.str
	if s == nil || r.err != nil {
		return ""
	}
	n := int(uint16(s.bs()))
	if s.err != nil || n > (s.end-s.p)/16 {
		r.fail(errors.New("bad text length"))
		return ""
	}
	return s.utf16(n)
}

// skipWideText skips what wideText reads.
func (r *bitReader) skipWideText() {
	s := r.str
	if s == nil || r.err != nil {
		return
	}
	n := int(uint16(s.bs()))
	if s.err != nil || n > (s.end-s.p)/16 {
		r.fail(errors.New("bad text length"))
		return
	}
	s.skip(2 * n)
}

// wideSection prepares the data of the header or classes section of R2007
// and later: the count of its bits, its streams and the handle stream, which
// is empty for the classes.
func (f *rdFile) wideSection(d []byte) (data, hs *bitReader, err error) {
	r := &bitReader{b: d}
	// The count of the bits before the handles goes from its own start
	// (PROVENANCE.md, "Observed").
	hsAt := int64(r.rl())
	if r.err != nil || hsAt < 32 || hsAt > int64(len(d))*8 {
		return nil, nil, formatErr("data of %d bits in %d bytes", hsAt, len(d))
	}
	end, str, err := splitStrings(d, int(hsAt))
	if err != nil {
		return nil, nil, formatErr("%v", err)
	}
	r.setStrings(str)
	r.end = end
	return r, &bitReader{b: d, p: int(hsAt)}, nil
}
