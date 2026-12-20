package fswatch

import (
	"encoding/binary"
	"path/filepath"
	"strings"
)

// The Windows backend (rdcw_windows.go) keeps the parts that do not call
// Windows here: reading a ReadDirectoryChangesW buffer and choosing the
// roots to rescan. They build everywhere, so they are tested and fuzzed
// on every system.

// FILE_ACTION_* values of FILE_NOTIFY_INFORMATION.Action.
const (
	fileActionAdded          = 1
	fileActionRemoved        = 2
	fileActionModified       = 3
	fileActionRenamedOldName = 4
	fileActionRenamedNewName = 5
)

// notifyRecord is one FILE_NOTIFY_INFORMATION entry: an action and the
// entry's name relative to the watched directory, as UTF-16, with '\'
// between the elements of a name below a subdirectory.
type notifyRecord struct {
	action uint32
	name   []uint16
}

// notifyHeader is the size of FILE_NOTIFY_INFORMATION without its name:
// NextEntryOffset, Action and FileNameLength, each a DWORD.
const notifyHeader = 12

// parseNotify reads the records of a ReadDirectoryChangesW buffer. It
// stops at the first record that does not fit in buf (a short or
// corrupt buffer), and reports that as ok false; the records before it
// are returned. Names are copied out of buf.
func parseNotify(buf []byte) (recs []notifyRecord, ok bool) {
	off := 0
	for {
		if off < 0 || len(buf)-off < notifyHeader {
			return recs, false
		}
		next := binary.LittleEndian.Uint32(buf[off:])
		action := binary.LittleEndian.Uint32(buf[off+4:])
		n := binary.LittleEndian.Uint32(buf[off+8:])
		if n%2 != 0 || uint64(n) > uint64(len(buf)-off-notifyHeader) {
			return recs, false
		}
		name := make([]uint16, n/2)
		for i := range name {
			name[i] = binary.LittleEndian.Uint16(buf[off+notifyHeader+2*i:])
		}
		recs = append(recs, notifyRecord{action: action, name: name})
		if next == 0 {
			return recs, true
		}
		// The next record starts after this one's header and must lie
		// inside the buffer: a NextEntryOffset that does not move
		// forward would loop.
		if uint64(next) < notifyHeader || uint64(next) > uint64(len(buf)-off) {
			return recs, false
		}
		off += int(next)
	}
}

// route returns the roots to rescan for a change to the entry at full,
// reported by the handle on dir (watching its subtree when recursive).
// roots returns the scanner's roots whose path is p, compared as Windows
// compares names (without regard to case), so that a root given to Add
// as "Settings.json" matches the "settings.json" a notification names.
//
// The root that holds the entry is rescanned (its parent), and the entry
// itself when it is a root. Below a recursive handle the entry's parent
// may not be a root (it lies in a directory that is not watched, such as
// an ignored one): the nearest root above it is rescanned instead, which
// costs one listing and reports nothing it should not. A name with an 8.3
// short name in it ("PROGRA~1") cannot be matched with the roots, which
// have long names, so all is true: rescan every root of the handle.
func route(dir string, recursive bool, full string, roots func(string) []string) (out []string, all bool) {
	if below(full, dir) {
		rel := strings.TrimLeft(full[len(dir):], `\/`)
		for _, e := range strings.FieldsFunc(rel, func(r rune) bool { return r == '\\' || r == '/' }) {
			if isShortName(e) {
				return nil, true
			}
		}
	}
	out = append(out, roots(full)...)
	parent := filepath.Dir(full)
	if rs := roots(parent); len(rs) > 0 {
		return append(out, rs...), false
	}
	if !recursive || !below(full, dir) {
		return out, false
	}
	for d := filepath.Dir(parent); d == dir || below(d, dir); d = filepath.Dir(d) {
		if rs := roots(d); len(rs) > 0 {
			return append(out, rs...), false
		}
		if d == dir {
			break
		}
	}
	return out, false
}

// isShortName reports whether a name looks like an 8.3 short name that
// Windows made for a long one: at most 8 characters, a '~' followed by
// digits, then at most a dot and 3 characters, and no lower-case letters.
func isShortName(s string) bool {
	base, ext, _ := strings.Cut(s, ".")
	if len(base) == 0 || len(base) > 8 || len(ext) > 3 || strings.Contains(ext, ".") {
		return false
	}
	i := strings.LastIndexByte(base, '~')
	if i < 0 || i == len(base)-1 {
		return false
	}
	for _, c := range base[i+1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return strings.ToUpper(s) == s
}
