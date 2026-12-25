package terminfo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotFound is returned by Lookup when no directory on the search path
// holds an entry of that name.
var ErrNotFound = errors.New("terminfo: entry not found")

// systemDirs are the compiled-in directories ncurses searches last (the
// Debian list, plus /usr/lib/terminfo, which some systems use). Tests
// replace it.
var systemDirs = []string{"/etc/terminfo", "/lib/terminfo", "/usr/share/terminfo", "/usr/lib/terminfo"}

// Lookup finds the compiled entry for a terminal name, such as the value
// of $TERM, where ncurses looks for it, and parses it. The directories
// are searched in ncurses' order: $TERMINFO, $HOME/.terminfo, each
// directory in $TERMINFO_DIRS (an empty element stands for the system
// directories), then the system directories /etc/terminfo, /lib/terminfo,
// /usr/share/terminfo and /usr/lib/terminfo. In each it tries the
// letter subdirectory (x/xterm) and the hexadecimal one macOS uses
// (78/xterm). ncurses' hashed databases (terminfo.db) are not read, nor
// is an entry written into $TERMINFO itself ("hex:..." or "b64:...").
//
// Files that cannot be opened (missing, or in a directory the caller may
// not read) are skipped, as ncurses skips them, and so is anything that
// is not a regular file after symbolic links are followed (a directory,
// FIFO or device). The first file that opens is the answer: if it cannot
// be read or parsed, Lookup returns that error (Parse's errors wrap
// ErrFormat or are ErrTooLarge) without searching further. It reads at most
// DefaultMaxSize+1 bytes of it. Lookup returns an error wrapping ErrName
// for a name that is not a plain file name (as for Install), and
// ErrNotFound if no directory has the entry.
func Lookup(name string) (*Entry, error) {
	if !plainName(name) {
		return nil, fmt.Errorf("%w: %q", ErrName, name)
	}
	for _, dir := range searchDirs() {
		for _, sub := range []string{name[:1], fmt.Sprintf("%02x", name[0])} {
			p := filepath.Join(dir, sub, name)
			if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
				continue // missing, or a directory, FIFO or device
			}
			f, err := os.Open(p)
			if err != nil {
				continue // unreadable: ncurses moves on too
			}
			b, err := io.ReadAll(io.LimitReader(f, DefaultMaxSize+1))
			f.Close()
			if err != nil {
				return nil, fmt.Errorf("terminfo: %w", err)
			}
			return Parse(b)
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrNotFound, name)
}

// plainName reports whether name can be a file name in a terminfo letter
// directory.
func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && !strings.ContainsAny(name, "/\\\x00")
}

// searchDirs lists the directories Lookup searches, in order, without
// repeats and without empty names.
func searchDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	add(os.Getenv("TERMINFO"))
	if home := os.Getenv("HOME"); home != "" {
		add(filepath.Join(home, ".terminfo"))
	}
	if list, ok := os.LookupEnv("TERMINFO_DIRS"); ok {
		for _, d := range filepath.SplitList(list) {
			if d == "" {
				for _, s := range systemDirs {
					add(s)
				}
			}
			add(d)
		}
	}
	for _, s := range systemDirs {
		add(s)
	}
	return dirs
}
