package dirs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Relation says how two paths lie to each other; see Compare.
//
// Experimental: another value than Apart may become the zero value, which
// Compare also returns with an error.
type Relation int

// The relations Compare reports. They read as "a is Same as, Inside or
// Holds b".
//
// Experimental: another value than Apart may become the zero value, which
// Compare also returns with an error.
const (
	Apart  Relation = iota // neither is the other or inside it
	Same                   // both name one file or folder
	Inside                 // a lies inside the folder b
	Holds                  // the folder a has b inside it
)

// String returns "apart", "same", "inside" or "holds".
func (r Relation) String() string {
	switch r {
	case Apart:
		return "apart"
	case Same:
		return "same"
	case Inside:
		return "inside"
	case Holds:
		return "holds"
	}
	return fmt.Sprintf("Relation(%d)", int(r))
}

// Compare tells whether the paths a and b name one folder (or file), or
// one lies inside the other, at any depth. Relative paths start at the
// working directory.
//
// Comparing the strings gets this wrong, so Compare asks the file system.
// Symbolic links and Windows junctions are followed, also one whose
// target does not exist yet. Existing items are told apart by identity
// (os.SameFile), so letter case, Unicode forms and Windows short names
// count as the file system counts them, and two hard links to a file are
// Same.
//
// Neither path has to exist. The names below the last existing folder are
// compared as that folder would store them: ignoring case if it, or else a
// folder above it on the same drive, is seen to do so (on Windows and
// macOS also when there is nothing to judge by). On macOS the two Unicode
// forms of an accented letter are one name.
//
// A folder reached twice by a means that is not a link, such as a Linux
// bind mount, a Windows subst drive or a junction on a network share, is
// recognised itself, but the folders above the place it was taken from
// are not seen as holding it.
//
// The answer is about the disk as it is now. An error means it could not
// be told: a path is empty, runs through a file or a loop of links, or
// may not be looked at.
//
// Experimental: another value than Apart may become the zero value, which
// Compare also returns with an error.
func Compare(a, b string) (Relation, error) {
	x, err := resolve(a)
	if err != nil {
		return Apart, fmt.Errorf("dirs: compare %q: %w", a, err)
	}
	y, err := resolve(b)
	if err != nil {
		return Apart, fmt.Errorf("dirs: compare %q: %w", b, err)
	}
	xe, ye := x.end(), y.end()
	switch {
	case len(x.tail) == 0 && len(y.tail) == 0:
		switch {
		case os.SameFile(xe.info, ye.info):
			return Same, nil
		case x.through(ye.info):
			return Inside, nil
		case y.through(xe.info):
			return Holds, nil
		}
	case len(y.tail) == 0: // only b exists
		if x.through(ye.info) {
			return Inside, nil
		}
	case len(x.tail) == 0: // only a exists
		if y.through(xe.info) {
			return Holds, nil
		}
	case os.SameFile(xe.info, ye.info):
		// Both go on below one folder. Below two different folders they
		// are apart: the file system has said that the first missing name
		// of the upper one is not the folder that leads to the lower one.
		return compareMissing(x, y), nil
	}
	return Apart, nil
}

// compareMissing compares the names that two paths have below one folder
// and that do not exist there.
func compareMissing(x, y location) Relation {
	exact := true
	for i := range min(len(x.tail), len(y.tail)) {
		s, t := normName(x.tail[i]), normName(y.tail[i])
		if s == t {
			continue
		}
		if !strings.EqualFold(s, t) {
			return Apart
		}
		exact = false
	}
	if !exact && !ignoresCase(x.chain) {
		return Apart
	}
	switch {
	case len(x.tail) > len(y.tail):
		return Inside
	case len(x.tail) < len(y.tail):
		return Holds
	}
	return Same
}

// level is one existing item on the way to a path.
type level struct {
	path string // without links
	info fs.FileInfo
}

// location is a path as the file system sees it: the items that exist,
// from the root down, and the names below the last of them that do not.
type location struct {
	chain []level
	tail  []string
}

func (l location) end() level { return l.chain[len(l.chain)-1] }

// through reports whether fi is one of the existing items on the way.
func (l location) through(fi fs.FileInfo) bool {
	for _, v := range l.chain {
		if os.SameFile(v.info, fi) {
			return true
		}
	}
	return false
}

// maxLinks is how many links one path may lead through.
const maxLinks = 40

// resolve walks path as the system would, one name at a time, following
// links. It does not clean ".." away first: after a link to a folder,
// ".." is that folder's parent (on Windows, which cleans, it is not).
func resolve(path string) (location, error) {
	var l location
	if path == "" {
		return l, errors.New("empty path")
	}
	switch {
	case runtime.GOOS == "windows":
		full, err := filepath.Abs(path)
		if err != nil {
			return l, err
		}
		path = full
	case !filepath.IsAbs(path):
		wd, err := os.Getwd()
		if err != nil {
			return l, err
		}
		path = wd + string(os.PathSeparator) + path
	}
	vol := filepath.VolumeName(path)
	if err := l.restart(vol); err != nil {
		return l, err
	}
	rest := names(path[len(vol):])
	links := 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case ".":
			continue
		case "..":
			if n := len(l.tail); n > 0 {
				l.tail = l.tail[:n-1]
			} else if n := len(l.chain); n > 1 {
				l.chain = l.chain[:n-1]
			}
			continue
		}
		if len(l.tail) > 0 {
			l.tail = append(l.tail, name)
			continue
		}
		top := l.end()
		if !top.info.IsDir() {
			return l, &fs.PathError{Op: "stat", Path: filepath.Join(top.path, name), Err: syscall.ENOTDIR}
		}
		next := filepath.Join(top.path, name)
		fi, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			l.tail = append(l.tail, name)
			continue
		}
		if err != nil {
			return l, err
		}
		// A Windows junction is ModeIrregular, not ModeSymlink.
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			target, err := os.Readlink(next)
			switch {
			case err == nil && !isVolume(target) && (fi.Mode()&fs.ModeSymlink != 0 || leadsTo(next, target)):
				if links++; links > maxLinks {
					return l, errors.New("too many links")
				}
				if runtime.GOOS == "windows" {
					target = filepath.Clean(target)
				}
				v := filepath.VolumeName(target)
				switch {
				case filepath.IsAbs(target):
					if err := l.restart(v); err != nil {
						return l, err
					}
					target = target[len(v):]
				case target != "" && os.IsPathSeparator(target[0]):
					l.chain = l.chain[:1] // the root of the link's drive
				}
				rest = append(names(target), rest...)
				continue
			case err != nil && fi.Mode()&fs.ModeSymlink != 0:
				return l, err
			}
			// A drive mounted on a folder stays where it is, so that the
			// folders above it still hold it. So does a junction whose
			// target is not a path of this computer, and any other kind
			// of reparse point.
			if st, err := os.Stat(next); err == nil {
				fi = st
			}
		}
		l.chain = append(l.chain, level{next, fi})
	}
	return l, nil
}

// restart makes the root of the volume vol the whole chain.
func (l *location) restart(vol string) error {
	root := vol + string(os.PathSeparator)
	fi, err := os.Stat(root)
	if err != nil {
		return err
	}
	l.chain = append(l.chain[:0], level{root, fi})
	return nil
}

// names splits a path into its names, without the empty ones.
func names(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) })
}

// isVolume reports whether a link target is a whole Windows volume, as
// for a drive mounted on a folder, and not a folder on one.
func isVolume(target string) bool {
	rest, ok := strings.CutPrefix(target, `\\?\Volume{`)
	if !ok {
		rest, ok = strings.CutPrefix(target, `\??\Volume{`)
	}
	_, folder, _ := strings.Cut(rest, `\`)
	return ok && folder == ""
}

// leadsTo reports whether the junction link leads to what target names
// here. One on a network share does not: the server follows it, and
// target is a path on the server's own drives. A junction that leads
// nowhere is taken at its word.
func leadsTo(link, target string) bool {
	to, err := os.Stat(link)
	if err != nil {
		return true
	}
	fi, err := os.Stat(target)
	return err == nil && os.SameFile(to, fi)
}

// ignoresCase reports whether the last folder of chain takes two names
// that differ in case for one. It looks and writes nothing: it asks for an
// existing name in the other case, first a name in the folder, then the
// folder's own name in the folder above, and so on up its drive.
func ignoresCase(chain []level) bool {
	i := len(chain) - 1
	if folds, ok := probeFolder(chain[i].path); ok {
		return folds
	}
	for ; i > 0 && sameDevice(chain[i-1].info, chain[i].info); i-- {
		if folds, ok := probeName(chain[i-1].path, filepath.Base(chain[i].path)); ok {
			return folds
		}
	}
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "ios"
}

// probeFolder judges dir by one of its entries; ok is false when it has
// none with a letter, or cannot be read.
func probeFolder(dir string) (folds, ok bool) {
	f, err := os.Open(dir)
	if err != nil {
		return false, false
	}
	defer f.Close()
	list, _ := f.Readdirnames(256) // what was read counts, also with an error
	for _, name := range list {
		other := swapCase(name)
		if other == name {
			continue
		}
		if slices.Contains(list, other) {
			return false, true // two entries
		}
		if folds, ok := probeName(dir, name); ok {
			return folds, true
		}
	}
	return false, false
}

// lstatName is os.Lstat; a variable so that tests can stand in for a file
// system that ignores case.
var lstatName = os.Lstat

// probeName looks up the existing name of dir in the other case.
func probeName(dir, name string) (folds, ok bool) {
	other := swapCase(name)
	if other == name {
		return false, false
	}
	a, err := lstatName(filepath.Join(dir, other))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, false
	}
	// Asked second: a name that has gone meanwhile tells nothing.
	b, err2 := lstatName(filepath.Join(dir, name))
	if err2 != nil {
		return false, false
	}
	return err == nil && os.SameFile(a, b), true
}

// swapCase changes the case of the ASCII letters, which every file system
// that ignores case knows.
func swapCase(s string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' {
			return r ^ 0x20
		}
		return r
	}, s)
}
