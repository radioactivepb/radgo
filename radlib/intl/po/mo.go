package po

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	moMagic      = 0x950412de
	moHeaderSize = 28
	// moSysdepHeaderSize is the header of minor revision 1, which adds
	// the system-dependent tables.
	moSysdepHeaderSize = 48
)

// ReadMO reads a GNU MO file, little- or big-endian, major revision 0 or
// 1. Entries come in the file's order (sorted by key); the entry with an
// empty key is the Header. MO files carry no comments, flags or
// untranslated entries.
//
// The system-dependent strings of minor revision 1, which msgfmt writes
// for c-format messages that use the <inttypes.h> macros or glibc's "I"
// flag, follow the others. They are read as msgunfmt reads them: in the
// PO file's own form ("%<PRIu64>", "%Id"), with the flag "c-format".
//
// Every table offset and length is checked against the input; strings
// may be shared between entries, but their lengths together are bounded
// by Options.MaxSize. Errors wrap ErrFormat, ErrTooLarge or
// ErrUnsupported, or come from r.
func ReadMO(r io.Reader, o *Options) (*File, error) {
	max, items := o.limits()
	data, err := readAll(r, max)
	if err != nil {
		return nil, err
	}
	if len(data) < moHeaderSize {
		return nil, moErr("file shorter than its header")
	}
	var bo binary.ByteOrder
	switch {
	case binary.LittleEndian.Uint32(data) == moMagic:
		bo = binary.LittleEndian
	case binary.BigEndian.Uint32(data) == moMagic:
		bo = binary.BigEndian
	default:
		return nil, moErr("bad magic number")
	}
	if rev := bo.Uint32(data[4:]) >> 16; rev > 1 {
		return nil, moErr("unknown major revision %d", rev)
	}
	n := uint64(bo.Uint32(data[8:]))
	origTab, transTab := uint64(bo.Uint32(data[12:])), uint64(bo.Uint32(data[16:]))
	if n > uint64(items) {
		return nil, fmt.Errorf("po: mo file has %d strings, more than the limit: %w", n, ErrTooLarge)
	}
	size := uint64(len(data))
	if origTab+n*8 > size || transTab+n*8 > size {
		return nil, moErr("string table out of range")
	}
	s := string(data) // one copy; every string below is a substring of it
	budget := uint64(max)
	str := func(tab, i uint64) (string, error) {
		length := uint64(bo.Uint32(data[tab+i*8:]))
		off := uint64(bo.Uint32(data[tab+i*8+4:]))
		if off+length >= size || data[off+length] != 0 {
			return "", moErr("string %d out of range or not terminated", i)
		}
		if length > budget {
			return "", fmt.Errorf("po: mo strings longer than %d bytes in all: %w", max, ErrTooLarge)
		}
		budget -= length
		v := s[off : off+length]
		if !utf8.ValidString(v) {
			return "", moErr("string %d is not UTF-8", i)
		}
		return v, nil
	}
	f := &File{Entries: make([]*Entry, 0, n)}
	left := items - int(n)
	add := func(i uint64, orig, trans string, flags []string) error {
		e := &Entry{Flags: flags}
		key := orig
		if c, rest, ok := strings.Cut(key, "\x04"); ok {
			e.Context, key = c, rest
		}
		e.ID, e.IDPlural, _ = strings.Cut(key, "\x00")
		parts := strings.Count(trans, "\x00") + 1
		if parts > MaxPlurals {
			return moErr("string %d has more than %d plural forms", i, MaxPlurals)
		}
		if left -= parts; left < 0 {
			return fmt.Errorf("po: mo file has more strings than the limit: %w", ErrTooLarge)
		}
		e.Str = strings.Split(trans, "\x00")
		if orig == "" {
			if f.Header.Str != nil {
				return moErr("two header entries")
			}
			f.Header = *e
			return nil
		}
		f.Entries = append(f.Entries, e)
		return nil
	}
	for i := uint64(0); i < n; i++ {
		orig, err := str(origTab, i)
		if err != nil {
			return nil, err
		}
		trans, err := str(transTab, i)
		if err != nil {
			return nil, err
		}
		if err := add(i, orig, trans, nil); err != nil {
			return nil, err
		}
	}
	if bo.Uint32(data[4:])&0xffff >= 1 {
		if err := readSysdep(data, bo, &budget, &left, add); err != nil {
			return nil, err
		}
	}
	if err := f.checkCharset(); err != nil {
		return nil, err
	}
	return f, nil
}

// segmentsEnd ends the segment list of a system-dependent string.
const segmentsEnd = 1<<32 - 1

// readSysdep reads the system-dependent strings of an MO file of minor
// revision 1. Each is stored as static text with references to names
// ("PRIu64", "I") between, to be replaced by what the running system
// writes for them; here they are written as a PO file writes them.
// budget and left are what remains of the size and item limits.
func readSysdep(data []byte, bo binary.ByteOrder, budget *uint64, left *int, add func(i uint64, orig, trans string, flags []string) error) error {
	size := uint64(len(data))
	if size < moSysdepHeaderSize {
		return moErr("file shorter than its header")
	}
	u32 := func(off uint64) uint64 { return uint64(bo.Uint32(data[off:])) }
	nSeg, segTab := u32(28), u32(32)
	n, origTab, transTab := u32(36), u32(40), u32(44)
	if segTab+nSeg*8 > size || origTab+n*4 > size || transTab+n*4 > size {
		return moErr("system-dependent table out of range")
	}
	if n > uint64(max(*left, 0)) {
		return fmt.Errorf("po: mo file has more strings than the limit: %w", ErrTooLarge)
	}
	*left -= int(n)
	spend := func(k uint64) error {
		if k > *budget {
			return fmt.Errorf("po: mo system-dependent strings over the size limit: %w", ErrTooLarge)
		}
		*budget -= k
		return nil
	}
	var b strings.Builder
	str := func(at uint64) (string, error) {
		if at+4 > size {
			return "", moErr("system-dependent string out of range")
		}
		b.Reset()
		from := u32(at)
		for pair := at + 4; ; pair += 8 {
			if pair+8 > size {
				return "", moErr("system-dependent string out of range")
			}
			length, ref := u32(pair), u32(pair+4)
			if from+length > size {
				return "", moErr("system-dependent string out of range")
			}
			// The pair itself counts too, so that empty segments
			// cannot be walked without end.
			if err := spend(length + 8); err != nil {
				return "", err
			}
			b.Write(data[from : from+length])
			from += length
			if ref == segmentsEnd {
				break
			}
			if ref >= nSeg {
				return "", moErr("system-dependent segment %d out of range", ref)
			}
			nameLen, nameOff := u32(segTab+ref*8), u32(segTab+ref*8+4)
			if nameLen == 0 || nameOff+nameLen > size || data[nameOff+nameLen-1] != 0 {
				return "", moErr("system-dependent segment %d out of range or not terminated", ref)
			}
			if err := spend(nameLen); err != nil {
				return "", err
			}
			name, _, _ := bytes.Cut(data[nameOff:nameOff+nameLen], []byte{0})
			if len(name) > 1 { // a macro; "I" is a flag and stands bare
				b.WriteByte('<')
				b.Write(name)
				b.WriteByte('>')
			} else {
				b.Write(name)
			}
		}
		s, ok := strings.CutSuffix(b.String(), "\x00")
		if !ok || !utf8.ValidString(s) {
			return "", moErr("system-dependent string not terminated or not UTF-8")
		}
		return strings.Clone(s), nil
	}
	for i := uint64(0); i < n; i++ {
		orig, err := str(u32(origTab + i*4))
		if err != nil {
			return err
		}
		trans, err := str(u32(transTab + i*4))
		if err != nil {
			return err
		}
		// add counts the plural forms; the string itself was counted
		// above.
		*left++
		if err := add(i, orig, trans, []string{"c-format"}); err != nil {
			return err
		}
	}
	return nil
}

// needsSysdep reports whether s, in a c-format message, has a directive
// with an <inttypes.h> macro, such as "%<PRIu64>".
func needsSysdep(s string) bool {
	for {
		i := strings.Index(s, "<PRI")
		if i < 0 {
			return false
		}
		j := i
		for j > 0 && strings.IndexByte("-+ #'I0123456789.*$", s[j-1]) >= 0 {
			j--
		}
		if j > 0 && s[j-1] == '%' {
			return true
		}
		s = s[i+4:]
	}
}

// cFormat reports whether e is flagged as holding C format strings.
func (e *Entry) cFormat() bool {
	return slices.Contains(e.Flags, "c-format") || slices.Contains(e.Flags, "objc-format")
}

// withoutField returns a header's text without the lines of one field.
func withoutField(header, name string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(header, "\n") {
		if !strings.HasPrefix(line, name+":") {
			b.WriteString(line)
		}
	}
	return b.String()
}

func moErr(format string, a ...any) error {
	return fmt.Errorf("po: mo: "+format+": %w", append(a, ErrFormat)...)
}

// WriteMO writes f as a little-endian GNU MO file (revision 0, no hash
// table), the bytes msgfmt --no-hash writes for the same catalog: the
// header without its POT-Creation-Date field, so that the file does not
// change with the date it was made, and every translated entry, leaving
// out fuzzy, obsolete and untranslated ones (an entry is untranslated
// when Translated reports false).
//
// System-dependent strings are not written. A c-format entry that uses an
// <inttypes.h> macro ("%<PRIu64>") is an error wrapping ErrUnsupported,
// since a program would not find it; msgfmt compiles such a file. glibc's "I" flag ("%Id") is stored as written,
// which glibc reads and other C libraries may not.
//
// Two entries with the same context and msgid are an error wrapping
// ErrDuplicate. A msgid with a NUL, a context with a NUL or "\x04" and a
// file over 4 GiB (wrapping ErrTooLarge) are errors too.
func (f *File) WriteMO(w io.Writer) error {
	type pair struct{ orig, trans string }
	var pairs []pair
	if slices.ContainsFunc(f.Header.Str, hasNUL) {
		return errors.New("po: the header has a NUL")
	}
	if len(f.Header.Str) > 0 {
		header := withoutField(f.Header.Str[0], "POT-Creation-Date")
		pairs = append(pairs, pair{"", strings.Join(append([]string{header}, f.Header.Str[1:]...), "\x00")})
	}
	for _, e := range f.Entries {
		if e.Obsolete || e.Fuzzy() || !e.Translated() {
			continue
		}
		if strings.Contains(e.ID, "\x00") || strings.Contains(e.IDPlural, "\x00") || strings.Contains(e.Context, "\x00") ||
			strings.Contains(e.Context, "\x04") {
			return fmt.Errorf("po: msgid %q has a NUL or a context with \\x04", e.ID)
		}
		if e.cFormat() && (needsSysdep(e.ID) || needsSysdep(e.IDPlural) || slices.ContainsFunc(e.Str, needsSysdep)) {
			return fmt.Errorf("%w: WriteMO does not write the system-dependent string %q needs", ErrUnsupported, e.ID)
		}
		// NUL separates the plural forms in a .mo file.
		if slices.ContainsFunc(e.Str, hasNUL) {
			return fmt.Errorf("po: translation of %q has a NUL", e.ID)
		}
		orig := Key(e.Context, e.ID)
		if e.IDPlural != "" {
			orig += "\x00" + e.IDPlural
		}
		pairs = append(pairs, pair{orig, strings.Join(e.Str, "\x00")})
	}
	// Sorted by the msgid part (context included), as gettext's binary
	// search compares the original string up to its first NUL.
	key := func(s string) string { k, _, _ := strings.Cut(s, "\x00"); return k }
	sort.SliceStable(pairs, func(i, j int) bool { return key(pairs[i].orig) < key(pairs[j].orig) })
	for i := 1; i < len(pairs); i++ {
		if key(pairs[i].orig) == key(pairs[i-1].orig) {
			return fmt.Errorf("po: %q: %w", key(pairs[i].orig), ErrDuplicate)
		}
	}
	n := uint64(len(pairs))
	origTab := uint64(moHeaderSize)
	transTab := origTab + n*8
	off := transTab + n*8
	total := off
	for _, p := range pairs {
		total += uint64(len(p.orig)) + uint64(len(p.trans)) + 2
	}
	if total > 1<<32-1 {
		return fmt.Errorf("po: mo file over 4 GiB: %w", ErrTooLarge)
	}
	bw := bufio.NewWriter(w)
	var b [8]byte
	put := func(vs ...uint64) {
		for _, v := range vs {
			binary.LittleEndian.PutUint32(b[:4], uint32(v))
			bw.Write(b[:4])
		}
	}
	put(moMagic, 0, n, origTab, transTab, 0, off)
	o := off
	for _, p := range pairs {
		put(uint64(len(p.orig)), o)
		o += uint64(len(p.orig)) + 1
	}
	for _, p := range pairs {
		put(uint64(len(p.trans)), o)
		o += uint64(len(p.trans)) + 1
	}
	for _, p := range pairs {
		bw.WriteString(p.orig)
		bw.WriteByte(0)
	}
	for _, p := range pairs {
		bw.WriteString(p.trans)
		bw.WriteByte(0)
	}
	return bw.Flush()
}

func hasNUL(s string) bool { return strings.IndexByte(s, 0) >= 0 }
