package po

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	moMagic      = 0x950412de
	moHeaderSize = 28
)

// ReadMO reads a GNU MO file, little- or big-endian, revision 0 or 1
// (the system-dependent strings of revision 1 are not read). Entries come
// in the file's order (sorted by key); the entry with an empty key is the
// Header. MO files carry no comments, flags or untranslated entries.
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
	for i := uint64(0); i < n; i++ {
		orig, err := str(origTab, i)
		if err != nil {
			return nil, err
		}
		trans, err := str(transTab, i)
		if err != nil {
			return nil, err
		}
		e := &Entry{}
		key := orig
		if c, rest, ok := strings.Cut(key, "\x04"); ok {
			e.Context, key = c, rest
		}
		e.ID, e.IDPlural, _ = strings.Cut(key, "\x00")
		parts := strings.Count(trans, "\x00") + 1
		if parts > MaxPlurals {
			return nil, moErr("string %d has more than %d plural forms", i, MaxPlurals)
		}
		if left -= parts; left < 0 {
			return nil, fmt.Errorf("po: mo file has more strings than the limit: %w", ErrTooLarge)
		}
		e.Str = strings.Split(trans, "\x00")
		if orig == "" {
			if f.Header.Str != nil {
				return nil, moErr("two header entries")
			}
			f.Header = *e
			continue
		}
		f.Entries = append(f.Entries, e)
	}
	if err := f.checkCharset(); err != nil {
		return nil, err
	}
	return f, nil
}

func moErr(format string, a ...any) error {
	return fmt.Errorf("po: mo: "+format+": %w", append(a, ErrFormat)...)
}

// WriteMO writes f as a little-endian GNU MO file (revision 0, no hash
// table), as msgfmt does by default: the header and every translated
// entry, leaving out fuzzy, obsolete and untranslated ones (an entry is
// untranslated when Translated reports false). Two entries with the same
// context and msgid are an error wrapping ErrDuplicate; so is a string
// that cannot be stored (a msgid with NUL, or a file over 4 GiB).
func (f *File) WriteMO(w io.Writer) error {
	type pair struct{ orig, trans string }
	var pairs []pair
	if len(f.Header.Str) > 0 {
		pairs = append(pairs, pair{"", strings.Join(f.Header.Str, "\x00")})
	}
	for _, e := range f.Entries {
		if e.Obsolete || e.Fuzzy() || !e.Translated() {
			continue
		}
		if strings.Contains(e.ID, "\x00") || strings.Contains(e.IDPlural, "\x00") || strings.Contains(e.Context, "\x00") ||
			strings.Contains(e.Context, "\x04") {
			return fmt.Errorf("po: msgid %q has a NUL or a context with \\x04", e.ID)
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
