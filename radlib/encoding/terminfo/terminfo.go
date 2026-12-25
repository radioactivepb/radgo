// Package terminfo reads compiled terminfo entries, the files that
// ncurses' tic writes and that programs look up by $TERM (term(5),
// "Storage format"): both the classic format with 16-bit numbers (magic
// 0432) and the format with 32-bit numbers that ncurses 6.1 and later
// write when a number does not fit in 16 bits (magic 01036), each with
// the extended section of user-defined capabilities that tic -x adds.
// Install puts a compiled entry where ncurses looks for it, for a
// terminal emulator that ships its own entry; Lookup finds the entry for
// a terminal name where ncurses would ($TERMINFO, ~/.terminfo,
// $TERMINFO_DIRS and the system directories).
//
//	b, err := os.ReadFile("/usr/share/terminfo/x/xterm-256color")
//	if err != nil {
//		return err
//	}
//	e, err := terminfo.Parse(b)
//	if err != nil {
//		return err
//	}
//	fmt.Println(e.Names[0], e.ExtBools["RGB"])
//	if len(e.Nums) > terminfo.NumMaxColors {
//		fmt.Println(e.Nums[terminfo.NumMaxColors])
//	}
//
// Standard capabilities are kept by their index in term(5) order (the
// order of ncurses' term.h); a few are named by constants here. An entry
// ends each list at the last capability it sets (vt100's has 7 numbers,
// too few for NumMaxColors), so check the length first.
//
// There is no table of every standard capability name, no reader for
// ncurses' hashed databases (terminfo.db), no compiler from terminfo
// source and no tparm.
//
// # Security
//
// Parse is meant for untrusted input, and Lookup reads every file through
// it: it reads at most DefaultMaxSize bytes (the largest entry ncurses
// reads), checks every count against the bytes left before allocating
// for it, and is fuzzed. Lookup takes the name from the caller (often
// $TERM) and refuses one that is not a plain file name, so it cannot
// leave the search directories. Parse is strict:
// any count, offset or string that does not fit is an error wrapping
// ErrFormat, where ncurses quietly treats some of them as absent.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Contributed from RadTerm (radterm #32, #52). Checked against ncurses
// 6.4's infocmp on the entries a Debian system installs and on RadTerm's
// own entry; not checked against ncurses 5 or other terminfo readers.
package terminfo

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxSize is the largest compiled entry Parse reads, in bytes: the
// limit ncurses itself puts on an entry with its extended section
// (MAX_ENTRY_SIZE). It is fixed: no option changes it. ncurses refuses
// classic-format entries over 4096 bytes (MAX_ENTRY_SIZE1); Parse accepts
// up to this size for both formats.
const DefaultMaxSize = 32768

// Errors returned by Parse and Install.
var (
	// ErrFormat is wrapped by every error about a malformed entry.
	ErrFormat = errors.New("terminfo: malformed compiled entry")
	// ErrTooLarge is returned for an entry over DefaultMaxSize bytes.
	ErrTooLarge = errors.New("terminfo: compiled entry too large")
	// ErrMagic wraps ErrFormat: the data does not start with the magic
	// number of either compiled format.
	ErrMagic = fmt.Errorf("%w: unknown magic number", ErrFormat)
	// ErrName is wrapped by Install's error for a name that is not a
	// plain file name or not one of the entry's names.
	ErrName = errors.New("terminfo: bad entry name")
)

// Indices of a few standard capabilities in Entry.Bools, Entry.Nums and
// Entry.Strings, in term(5) order; the capability name is in each
// comment.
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

// Values in Entry.Nums for a number that is not set.
const (
	NumAbsent    = -1
	NumCancelled = -2
)

// Entry is a compiled terminfo entry. Parse never returns nil maps.
type Entry struct {
	// Names are the entry's names: the primary name first, then the
	// aliases; the last of several is usually a description.
	Names []string
	// Bools are the standard boolean capabilities by index, up to the
	// last one the entry sets: check the length before indexing.
	Bools []bool
	// Nums are the standard numeric capabilities by index, up to the
	// last one the entry sets: check the length before indexing.
	// NumAbsent and NumCancelled mark ones that are not set. Numbers from
	// the classic format are sign-extended from 16 bits.
	Nums []int32
	// Strings are the standard string capabilities that are set, by
	// index; absent and cancelled ones are left out.
	Strings map[int]string
	// ExtBools, ExtNums and ExtStrings are the extended (user-defined)
	// capabilities that are set, by name: booleans that are true,
	// numbers that are not absent or cancelled (so not negative),
	// strings that are not absent or cancelled.
	ExtBools   map[string]bool
	ExtNums    map[string]int32
	ExtStrings map[string]string
}

// The magic numbers of the two formats.
const (
	magic16 = 0o432
	magic32 = 0o1036
)

// Parse reads a compiled entry. It returns an error wrapping ErrFormat
// (ErrMagic for data in neither format) for a malformed entry, and
// ErrTooLarge for one over DefaultMaxSize bytes. It does not keep a
// reference to b.
func Parse(b []byte) (*Entry, error) {
	if len(b) > DefaultMaxSize {
		return nil, ErrTooLarge
	}
	p := parser{b: b}
	return p.parse()
}

type parser struct {
	b    []byte
	pos  int
	err  error
	nlen int // bytes per number: 2 or 4
}

func (p *parser) fail(format string, args ...any) {
	if p.err == nil {
		p.err = fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, args...))
	}
}

func (p *parser) left() int { return len(p.b) - p.pos }

func (p *parser) u16(what string) int {
	if p.err != nil {
		return 0
	}
	if p.left() < 2 {
		p.fail("%s at byte %d runs past the end (%d bytes)", what, p.pos, len(p.b))
		return 0
	}
	v := int(binary.LittleEndian.Uint16(p.b[p.pos:]))
	p.pos += 2
	return v
}

// num reads one number in the entry's width.
func (p *parser) num(what string) int32 {
	if p.err != nil {
		return 0
	}
	if p.left() < p.nlen {
		p.fail("%s at byte %d runs past the end (%d bytes)", what, p.pos, len(p.b))
		return 0
	}
	var v int32
	if p.nlen == 4 {
		v = int32(binary.LittleEndian.Uint32(p.b[p.pos:]))
	} else {
		v = int32(int16(binary.LittleEndian.Uint16(p.b[p.pos:])))
	}
	p.pos += p.nlen
	return v
}

func (p *parser) take(what string, n int) []byte {
	if p.err != nil {
		return nil
	}
	if n < 0 || n > p.left() {
		p.fail("%s: %d bytes at %d run past the end (%d bytes)", what, n, p.pos, len(p.b))
		return nil
	}
	p.pos += n
	return p.b[p.pos-n : p.pos]
}

// even skips the padding byte that aligns what follows to 2 bytes.
func (p *parser) even() {
	if p.pos%2 != 0 {
		p.take("padding", 1)
	}
}

// fits fails unless n more bytes are left; it guards allocations.
func (p *parser) fits(what string, n int) {
	if p.err == nil && n > p.left() {
		p.fail("%s need %d bytes; %d are left", what, n, p.left())
	}
}

// cstr returns the NUL-terminated string at off in table. table is
// already a copy of the input, so the result shares its memory: a
// hostile entry whose offsets all point into one long string costs no
// more memory than the table itself.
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
	return table[off : off+n]
}

// set reports whether a 16-bit string offset points at a value: 0xffff
// (-1) is absent and 0xfffe (-2) cancelled.
func set(off int) bool { return off < 0xfffe }

func (p *parser) parse() (*Entry, error) {
	e := &Entry{
		Strings:    map[int]string{},
		ExtBools:   map[string]bool{},
		ExtNums:    map[string]int32{},
		ExtStrings: map[string]string{},
	}
	switch magic := p.u16("magic"); {
	case p.err != nil:
		return nil, p.err
	case magic == magic16:
		p.nlen = 2
	case magic == magic32:
		p.nlen = 4
	default:
		return nil, fmt.Errorf("%w (%#o)", ErrMagic, magic)
	}
	nameSize, nBools, nNums, nStrs, tableSize := p.u16("names size"), p.u16("boolean count"), p.u16("number count"), p.u16("string count"), p.u16("table size")
	names := p.take("names", nameSize)
	if p.err != nil {
		return nil, p.err
	}
	if len(names) == 0 || bytes.IndexByte(names, 0) != len(names)-1 {
		p.fail("names %q are not one NUL-terminated string", names)
		return nil, p.err
	}
	e.Names = strings.Split(string(names[:len(names)-1]), "|")
	bools := p.take("booleans", nBools)
	e.Bools = make([]bool, len(bools))
	for i, v := range bools {
		e.Bools[i] = v == 1
	}
	p.even()
	p.fits("numbers, string offsets and table", p.nlen*nNums+2*nStrs+tableSize)
	if p.err != nil {
		return nil, p.err
	}
	e.Nums = make([]int32, nNums)
	for i := range e.Nums {
		e.Nums[i] = p.num("number")
	}
	offs := make([]int, nStrs)
	for i := range offs {
		offs[i] = p.u16("string offset")
	}
	table := string(p.take("string table", tableSize))
	for i, off := range offs {
		if set(off) {
			e.Strings[i] = p.cstr("string", table, off)
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	if p.pos == len(p.b) {
		return e, nil
	}
	if err := p.parseExt(e); err != nil {
		return nil, err
	}
	return e, nil
}

// parseExt reads the extended section (tic -x): user-defined
// capabilities with their names.
func (p *parser) parseExt(e *Entry) error {
	p.even()
	xBools, xNums, xStrs, xItems, xTable := p.u16("extended boolean count"), p.u16("extended number count"), p.u16("extended string count"), p.u16("extended item count"), p.u16("extended table size")
	if p.err != nil {
		return p.err
	}
	nCaps := xBools + xNums + xStrs
	// The item count is the strings really in the table: a name for
	// each capability and a value for each string that is set.
	if xItems > nCaps+xStrs || xItems < nCaps {
		p.fail("extended table holds %d strings; %d+%d+%d capabilities allow %d to %d", xItems, xBools, xNums, xStrs, nCaps, nCaps+xStrs)
		return p.err
	}
	p.fits("extended capabilities and table", xBools+p.nlen*xNums+2*(xStrs+nCaps)+xTable)
	if p.err != nil {
		return p.err
	}
	bools := p.take("extended booleans", xBools)
	p.even()
	nums := make([]int32, xNums)
	for i := range nums {
		nums[i] = p.num("extended number")
	}
	valOffs := make([]int, xStrs)
	for i := range valOffs {
		valOffs[i] = p.u16("extended string offset")
	}
	nameOffs := make([]int, nCaps)
	for i := range nameOffs {
		nameOffs[i] = p.u16("extended name offset")
	}
	xt := string(p.take("extended string table", xTable))
	if p.err != nil {
		return p.err
	}
	if p.pos != len(p.b) {
		p.fail("%d bytes after the extended section", len(p.b)-p.pos)
		return p.err
	}
	// Values come first in the table, then the names, whose offsets
	// count from where the values end.
	valEnd := 0
	vals := make([]string, xStrs)
	for i, off := range valOffs {
		if !set(off) {
			continue
		}
		vals[i] = p.cstr("extended string", xt, off)
		valEnd = max(valEnd, off+len(vals[i])+1)
	}
	for i, off := range nameOffs {
		name := p.cstr("extended name", xt, valEnd+off)
		if p.err != nil {
			return p.err
		}
		switch {
		case i < xBools:
			if bools[i] == 1 {
				e.ExtBools[name] = true
			}
		case i < xBools+xNums:
			if v := nums[i-xBools]; v >= 0 {
				e.ExtNums[name] = v
			}
		default:
			if j := i - xBools - xNums; set(valOffs[j]) {
				e.ExtStrings[name] = vals[j]
			}
		}
	}
	return nil
}

// Install writes compiled, a compiled entry, into dir as name, both
// where ncurses usually looks for it (dir/x/xterm-foo, by first letter)
// and where builds that name directories by the letter's hex code look
// (dir/78/xterm-foo, as on macOS), unless an identical file is there
// already. A terminal emulator uses it to install its own entry in a
// directory that it then names in $TERMINFO for its programs.
//
// name must be a plain file name (not empty, ".", "..", over 255 bytes,
// or holding '/', '\\' or NUL) and one of the entry's names; otherwise
// Install returns an error wrapping ErrName. compiled must parse;
// otherwise Install returns Parse's error. Either way it writes nothing.
//
// dir is created (mode 0755 before umask) if it does not exist; files
// get mode 0644 before umask. Writes stay inside dir: a letter directory
// that is a symbolic link or not a directory is an error. Each file is
// written to a new, randomly named temporary file next to it and renamed
// over the old one, so readers never see a partial entry. As for any
// directory a program installs into, dir must not be writable by users
// the caller does not trust: the final rename goes by path.
func Install(dir, name string, compiled []byte) error {
	if !plainName(name) {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	e, err := Parse(compiled)
	if err != nil {
		return err
	}
	// with two or more names the last is the description, which ncurses
	// never looks up
	names := e.Names
	if len(names) >= 2 {
		names = names[:len(names)-1]
	}
	found := false
	for _, n := range names {
		found = found || n == name
	}
	if !found {
		return fmt.Errorf("%w: %q is not a name of entry %q", ErrName, name, e.Names[0])
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("terminfo: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("terminfo: %w", err)
	}
	defer root.Close()
	for _, sub := range []string{name[:1], fmt.Sprintf("%02x", name[0])} {
		if err := install(root, dir, sub, name, compiled); err != nil {
			return fmt.Errorf("terminfo: %w", err)
		}
	}
	return nil
}

// install writes one copy of the entry as sub/name in root, which is dir
// opened.
func install(root *os.Root, dir, sub, name string, compiled []byte) error {
	fi, err := root.Lstat(sub)
	if errors.Is(err, fs.ErrNotExist) {
		if err := root.Mkdir(sub, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		fi, err = root.Lstat(sub)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", filepath.Join(dir, sub))
	}
	rel := sub + "/" + name
	if same(root, rel, compiled) {
		return nil
	}
	var rnd [8]byte
	rand.Read(rnd[:]) // never fails on Go 1.24 and later
	tmp := sub + "/." + name + ".tmp-" + hex.EncodeToString(rnd[:])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(compiled)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		// TODO(go1.25): use root.Rename once go.mod reaches Go 1.25 (os.Root
		// has no Rename before), so the final step stays inside the root.
		err = os.Rename(filepath.Join(dir, sub, filepath.Base(tmp)), filepath.Join(dir, sub, name))
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// same reports whether rel in root is a regular file holding b.
func same(root *os.Root, rel string, b []byte) bool {
	fi, err := root.Lstat(rel)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != int64(len(b)) {
		return false
	}
	f, err := root.Open(rel)
	if err != nil {
		return false
	}
	defer f.Close()
	old, err := io.ReadAll(io.LimitReader(f, int64(len(b))+1))
	return err == nil && bytes.Equal(old, b)
}
