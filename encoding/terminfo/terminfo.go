// Package terminfo reads compiled terminfo entries in the classic 16-bit
// storage format that ncurses' tic writes (term(5), "Storage format"),
// including the extended section of user-defined capabilities (tic -x),
// and installs a compiled entry where ncurses looks for it.
//
//	b, err := os.ReadFile("/usr/share/terminfo/x/xterm-256color")
//	if err != nil {
//		return err
//	}
//	e, err := terminfo.Parse(b)
//	if err != nil {
//		return err
//	}
//	fmt.Println(e.Names[0], e.Strings[terminfo.StrClearScreen])
//
// # Status
//
// Experimental: contributed from RadTerm, where this reader checked the
// compiled entry RadTerm installs for itself, and the installer put it in
// place. It was handed over as-is: the API has not been reviewed against
// API.md, it reads only the classic format (not ncurses 6.1's 32-bit
// format), extended booleans and numbers are reported by name only, and
// there is no compiler from terminfo source.
package terminfo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxSize is the largest compiled entry Parse reads, in bytes.
// ncurses limits the classic format to 4096 bytes and an entry with its
// extended section to 32768.
const DefaultMaxSize = 32768

// Errors Parse returns. Every malformed entry is reported as an error
// wrapping ErrFormat; one larger than DefaultMaxSize as ErrTooLarge.
var (
	ErrFormat   = errors.New("terminfo: malformed compiled entry")
	ErrTooLarge = errors.New("terminfo: compiled entry too large")
	// ErrMagic wraps ErrFormat: the entry is not in the classic format
	// (magic 0432); ncurses' 32-bit format (01036) is not read.
	ErrMagic = fmt.Errorf("%w: not the classic format", ErrFormat)
)

// Indices of a few standard capabilities in Entry.Bools, Entry.Nums and
// Entry.Strings, in term(5) order.
const (
	BoolAutoRightMargin = 1  // am
	BoolBackColorErase  = 28 // bce

	NumColumns   = 0  // cols
	NumInitTabs  = 1  // it
	NumLines     = 2  // lines
	NumMaxColors = 13 // colors
	NumMaxPairs  = 14 // pairs

	StrClearScreen = 5 // clear
)

// Entry is a compiled terminfo entry.
type Entry struct {
	// Names are the entry's names, the last usually a description.
	Names []string
	// Bools, Nums and Strings are the standard capabilities by index.
	// A number of -1 is absent and -2 cancelled; absent and cancelled
	// strings are left out of Strings.
	Bools   []bool
	Nums    []int16
	Strings map[int]string
	// ExtBools and ExtNums name the extended booleans and numbers, in
	// order; their values are not kept. ExtStrings holds the extended
	// strings by name; a cancelled one maps to "".
	ExtBools, ExtNums []string
	ExtStrings        map[string]string
}

// Parse reads b strictly: any length or offset that doesn't fit is an
// error, as it is for the readers that reject a whole entry. It never
// keeps a reference to b.
func Parse(b []byte) (*Entry, error) {
	if len(b) > DefaultMaxSize {
		return nil, ErrTooLarge
	}
	p := parser{b: b}
	e, err := p.parse()
	if err != nil {
		return nil, err
	}
	return e, nil
}

type parser struct {
	b   []byte
	pos int
	err error
}

func (p *parser) fail(format string, args ...any) {
	if p.err == nil {
		p.err = fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, args...))
	}
}

func (p *parser) u16(what string) int {
	if p.err != nil {
		return 0
	}
	if p.pos+2 > len(p.b) {
		p.fail("%s at byte %d runs past the end (%d bytes)", what, p.pos, len(p.b))
		return 0
	}
	v := int(binary.LittleEndian.Uint16(p.b[p.pos:]))
	p.pos += 2
	return v
}

func (p *parser) take(what string, n int) []byte {
	if p.err != nil {
		return nil
	}
	if n < 0 || p.pos+n > len(p.b) {
		p.fail("%s: %d bytes at %d run past the end (%d bytes)", what, n, p.pos, len(p.b))
		return nil
	}
	p.pos += n
	return p.b[p.pos-n : p.pos]
}

func (p *parser) even() {
	if p.pos%2 != 0 {
		p.take("padding", 1)
	}
}

// cstr returns the NUL-terminated string at off in table. It slices
// table rather than copying, so a hostile entry whose offsets all point
// into one long string costs no more memory than the table itself.
func (p *parser) cstr(what string, table string, off int) string {
	if p.err != nil {
		return ""
	}
	if off < 0 || off >= len(table) {
		p.fail("%s: offset %d is outside the %d-byte string table", what, off, len(table))
		return ""
	}
	n := strings.IndexByte(table[off:], 0)
	if n < 0 {
		p.fail("%s: string at %d has no end", what, off)
		return ""
	}
	return string(table[off : off+n])
}

func (p *parser) parse() (*Entry, error) {
	e := &Entry{}
	if magic := p.u16("magic"); p.err == nil && magic != 0o432 {
		return nil, fmt.Errorf("%w (magic %#o)", ErrMagic, magic)
	}
	nameSize, nBools, nNums, nStrs, tableSize := p.u16("names size"), p.u16("bool count"), p.u16("number count"), p.u16("string count"), p.u16("table size")
	names := p.take("names", nameSize)
	if p.err != nil {
		return nil, p.err
	}
	if len(names) == 0 || names[len(names)-1] != 0 {
		p.fail("names %q don't end in a NUL", names)
		return nil, p.err
	}
	e.Names = strings.Split(string(names[:len(names)-1]), "|")
	for _, v := range p.take("booleans", nBools) {
		e.Bools = append(e.Bools, v == 1)
	}
	p.even()
	// Every count below is checked against the bytes left before
	// anything is allocated for it.
	if p.err == nil && 2*nNums+2*nStrs > len(p.b)-p.pos {
		p.fail("%d numbers and %d strings don't fit in %d bytes", nNums, nStrs, len(p.b)-p.pos)
	}
	for range nNums {
		if p.err != nil {
			break
		}
		e.Nums = append(e.Nums, int16(p.u16("number")))
	}
	offs := make([]int, 0, nStrs)
	for range nStrs {
		if p.err != nil {
			break
		}
		offs = append(offs, p.u16("string offset"))
	}
	table := string(p.take("string table", tableSize))
	e.Strings = map[int]string{}
	for i, off := range offs {
		if off < 0xfffe { // 0xffff absent, 0xfffe cancelled
			e.Strings[i] = p.cstr("string", table, off)
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	if p.pos == len(p.b) {
		return e, nil
	}

	// The extended section (tic -x): user-defined capabilities with names.
	p.even()
	xBools, xNums, xStrs, xOffs, xTable := p.u16("extended bool count"), p.u16("extended number count"), p.u16("extended string count"), p.u16("extended offset count"), p.u16("extended table size")
	if p.err != nil {
		return nil, p.err
	}
	// The fourth count is the strings really in the table: a name for
	// each capability and a value for each string that isn't cancelled.
	if most := xBools + xNums + 2*xStrs; xOffs > most || xOffs < xBools+xNums+xStrs {
		p.fail("extended table holds %d strings; %d+%d+%d capabilities allow at most %d", xOffs, xBools, xNums, xStrs, most)
		return nil, p.err
	}
	if 2*(xStrs+xBools+xNums+xStrs) > len(p.b)-p.pos {
		p.fail("%d extended capabilities don't fit in %d bytes", xBools+xNums+xStrs, len(p.b)-p.pos)
		return nil, p.err
	}
	p.take("extended booleans", xBools)
	p.even()
	p.take("extended numbers", 2*xNums)
	valOffs := make([]int, xStrs)
	for i := range valOffs {
		valOffs[i] = p.u16("extended string offset")
	}
	nameOffs := make([]int, xBools+xNums+xStrs)
	for i := range nameOffs {
		nameOffs[i] = p.u16("extended name offset")
	}
	xt := string(p.take("extended string table", xTable))
	if p.err != nil {
		return nil, p.err
	}
	if p.pos != len(p.b) {
		p.fail("%d bytes after the extended section", len(p.b)-p.pos)
		return nil, p.err
	}
	// Values come first in the table, then the names, whose offsets
	// count from where the values end.
	valEnd := 0
	e.ExtStrings = map[string]string{}
	vals := make([]string, xStrs)
	for i, off := range valOffs {
		if off >= 0xfffe {
			continue
		}
		vals[i] = p.cstr("extended string", xt, off)
		valEnd = max(valEnd, off+len(vals[i])+1)
	}
	for i, off := range nameOffs {
		name := p.cstr("extended name", xt, valEnd+off)
		switch {
		case i < xBools:
			e.ExtBools = append(e.ExtBools, name)
		case i < xBools+xNums:
			e.ExtNums = append(e.ExtNums, name)
		default:
			e.ExtStrings[name] = vals[i-xBools-xNums]
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	return e, nil
}

// Install writes the compiled entry under dir, both as ncurses usually
// looks for it (dir/x/xterm-foo, by first letter) and as builds that hash
// directories by hex do (dir/78/xterm-foo), unless an identical file is
// there already. Each file is written to a temporary name and renamed into
// place. name must be a plain entry name: not empty, and with no slash.
func Install(dir, name string, compiled []byte) error {
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		return fmt.Errorf("terminfo: bad entry name %q", name)
	}
	for _, sub := range []string{name[:1], fmt.Sprintf("%02x", name[0])} {
		path := filepath.Join(dir, sub, name)
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, compiled) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("terminfo: %w", err)
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, compiled, 0o644); err != nil {
			return fmt.Errorf("terminfo: %w", err)
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return fmt.Errorf("terminfo: %w", err)
		}
	}
	return nil
}
