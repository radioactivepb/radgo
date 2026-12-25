// Package winname checks the names of files that are to be written on
// Windows. It is pure, so a program on any system can refuse what Windows
// would not keep as written: an archive about to be unpacked, a folder to
// be synced or the files of a setup program.
//
// Windows reads some names as something else than a file of that name (a
// stream after ":", a device such as NUL, a trailing dot that is
// dropped), and it takes names that differ only in case for one file.
//
//	if err := winname.Path("data/readme.txt"); err != nil {
//		return err // not safe to write on Windows
//	}
//
//	var set winname.Set // finds names that collide
//	for _, f := range files {
//		if err := set.Add(f.Name, f.IsDir); err != nil {
//			return err
//		}
//	}
//
// The functions are safe for concurrent use; use a Set from one goroutine.
//
// # Status
//
// Experimental: new in 0.7. Letter case is compared with Go's upper-case
// mapping, which is not the table that an NTFS volume holds, so a few rare
// letters may be judged differently. The names are not checked against a
// Windows machine by the tests.
package winname

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Limits. MaxComponent is what NTFS allows for one name, in UTF-16
// units. maxPath bounds a whole slash path, in bytes, so that checking a
// hostile list of names costs no more than the list's own size. It is not
// a limit of Windows.
const (
	MaxComponent = 255
	maxPath      = 1024
)

var reserved = []string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
	"COM0", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "COM¹", "COM²", "COM³",
	"LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³"}

// Reserved reports whether Windows takes the name for a device: the part
// before the first dot, without trailing spaces, in any case.
func Reserved(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return slices.Contains(reserved, strings.ToUpper(strings.TrimRight(base, " ")))
}

// Path checks a slash-separated path below a folder, such as
// "data/readme.txt": it must satisfy fs.ValidPath, not be ".", and each
// of its names must be one Windows keeps as written. A path of more than
// 1024 bytes is refused too: that bounds the check, and is not a limit of
// Windows.
func Path(p string) error {
	bad := func(why string) error { return fmt.Errorf("winname: file name %q: %s", p, why) }
	switch {
	case len(p) > maxPath:
		return fmt.Errorf("winname: file name of %d bytes, the limit is %d", len(p), maxPath)
	case p == "." || !fs.ValidPath(p):
		return bad("not a relative slash path")
	}
	for c := range strings.SplitSeq(p, "/") {
		if why := component(c); why != "" {
			return bad(why)
		}
	}
	return nil
}

func component(c string) string {
	switch {
	case len(utf16.Encode([]rune(c))) > MaxComponent:
		return "a name is longer than 255 characters"
	case strings.ContainsAny(c, `\:*?"<>|`):
		return `contains one of \ : * ? " < > |`
	case strings.ContainsFunc(c, func(r rune) bool { return unicode.IsControl(r) || r == 0x2028 || r == 0x2029 }):
		return "contains a control character"
	case strings.HasSuffix(c, ".") || strings.HasSuffix(c, " "):
		return "a name ends with a dot or space"
	case Reserved(c):
		return "is a Windows device name"
	}
	return ""
}

// Set finds paths that cannot be on a Windows disk together. The zero
// value is ready to use.
type Set struct {
	// One node for each name in each folder, keyed by the folder's
	// number and the name in upper case, as NTFS compares names.
	nodes map[setKey]setNode
}

type setKey struct {
	parent int
	upper  string
}

type setNode struct {
	id   int
	name string
	dir  bool
}

// Add checks p with Path and records it, as a folder when dir is true;
// its parent folders are recorded too. It fails when a name differs only
// in case from one added before, when a path is a file and a folder, or
// when a file is added twice.
func (s *Set) Add(p string, dir bool) error {
	if err := Path(p); err != nil {
		return err
	}
	if s.nodes == nil {
		s.nodes = map[setKey]setNode{}
	}
	parent, rest := 0, p
	for {
		name, after, more := strings.Cut(rest, "/")
		isDir := more || dir
		k := setKey{parent, strings.ToUpper(name)}
		n, ok := s.nodes[k]
		switch {
		case !ok:
			n = setNode{id: len(s.nodes) + 1, name: name, dir: isDir}
			s.nodes[k] = n
		case n.name != name:
			return fmt.Errorf("winname: file name %q: %q and %q differ only in case", p, n.name, name)
		case n.dir != isDir:
			return fmt.Errorf("winname: file name %q: %q is a file and a folder", p, name)
		case !isDir:
			return fmt.Errorf("winname: file name %q is there twice", p)
		}
		if !more {
			return nil
		}
		parent, rest = n.id, after
	}
}
