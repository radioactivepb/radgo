package xcursor

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxInheritDepth is how many levels of index.theme Inherits a lookup
// follows below the theme it starts from.
const MaxInheritDepth = 16

// maxIndexSize bounds how much of an index.theme file is read.
const maxIndexSize = 64 << 10

// DefaultSize is the cursor size used when XCURSOR_SIZE is unset or
// invalid, in pixels at scale 1.
const DefaultSize = 24

// DefaultTheme returns the user's cursor theme and size: XCURSOR_THEME
// (else "default") and XCURSOR_SIZE (else DefaultSize; values outside 1
// to DefaultMaxSide also give DefaultSize). The size is in pixels at
// scale 1; multiply by the output scale before File.Best.
func DefaultTheme() (name string, size int) {
	name = os.Getenv("XCURSOR_THEME")
	if name == "" {
		name = "default"
	}
	size = DefaultSize
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("XCURSOR_SIZE"))); err == nil && v > 0 && v <= DefaultMaxSide {
		size = v
	}
	return name, size
}

// SearchPath returns the directories that hold cursor themes, in lookup
// order. XCURSOR_PATH, a colon-separated list, replaces the whole list
// when set. Otherwise it is $XDG_DATA_HOME/icons (default
// ~/.local/share/icons), ~/.icons, icons under each of $XDG_DATA_DIRS
// (default /usr/local/share and /usr/share), and /usr/share/pixmaps. A
// leading "~" is replaced by $HOME; entries that would need an unset HOME
// are left out.
func SearchPath() []string {
	home := os.Getenv("HOME")
	expand := func(p string) string {
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home == "" {
				return ""
			}
			return home + p[1:]
		}
		return p
	}
	var out []string
	add := func(p string) {
		if p = expand(p); p != "" {
			out = append(out, p)
		}
	}
	if xp := os.Getenv("XCURSOR_PATH"); xp != "" {
		for _, p := range strings.Split(xp, ":") {
			add(p)
		}
		return out
	}
	if dh := os.Getenv("XDG_DATA_HOME"); dh != "" {
		add(filepath.Join(dh, "icons"))
	} else {
		add("~/.local/share/icons")
	}
	add("~/.icons")
	dd := os.Getenv("XDG_DATA_DIRS")
	if dd == "" {
		dd = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(dd, ":") {
		if d != "" {
			add(filepath.Join(d, "icons"))
		}
	}
	add("/usr/share/pixmaps")
	return out
}

// Theme finds cursors in an installed theme. The zero value looks in the
// "default" theme on SearchPath. A Theme does no I/O until Find or Load
// and caches nothing, so it sees themes installed while it is in use. It
// is safe for concurrent use if its fields are not changed.
type Theme struct {
	// Name is the theme's directory name, such as "Adwaita"; "" means
	// "default".
	Name string
	// Path lists the directories that hold themes; nil means SearchPath().
	Path []string
	// Options holds the limits for Load; nil means the defaults.
	Options *Options
}

// Find returns the path of the cursor file called name. It looks for
// <dir>/<theme>/cursors/<name> in each directory of the path, then in
// the themes that theme inherits from, depth first in the order listed,
// then the same way from the "default" theme. What a theme inherits from
// is the first line starting "Inherits=" of the first of its index.theme
// files on the path that has one, read as libXcursor reads it: in any
// group, names split at commas, semicolons, colons and white space. A
// theme already visited is skipped, so Inherits cycles end. It
// returns an error wrapping ErrNotFound when no theme has the cursor.
func (t *Theme) Find(name string) (string, error) {
	if !validCursorName(name) {
		return "", fmt.Errorf("%w: bad cursor name %q", ErrNotFound, name)
	}
	return t.FindAny(name)
}

// FindAny is Find for a cursor that goes by several names, such as
// "text", "xterm" and "ibeam", the preferred one first. In each theme, in
// the order Find visits them, it tries all the names before it goes on to
// the next theme. So a cursor of the user's theme under an old name wins
// over one of the "default" theme under a new name, which calling Find
// for one name after another gets wrong. Names that can't be a cursor
// file are skipped.
func (t *Theme) FindAny(names ...string) (string, error) {
	path := t.Path
	if path == nil {
		path = SearchPath()
	}
	theme := t.Name
	if theme == "" {
		theme = "default"
	}
	valid := make([]string, 0, len(names))
	for _, n := range names {
		if validCursorName(n) {
			valid = append(valid, n)
		}
	}
	seen := map[string]bool{}
	if p, ok := find(path, theme, valid, seen, 0); ok {
		return p, nil
	}
	if p, ok := find(path, "default", valid, seen, 0); ok {
		return p, nil
	}
	if len(names) == 1 {
		return "", fmt.Errorf("%w: %q in theme %q", ErrNotFound, names[0], theme)
	}
	return "", fmt.Errorf("%w: any of %q in theme %q", ErrNotFound, names, theme)
}

// Load finds the cursor called name (see Find) and decodes it with the
// Theme's Options.
func (t *Theme) Load(name string) (*File, error) {
	p, err := t.Find(name)
	if err != nil {
		return nil, err
	}
	return t.load(p)
}

// LoadAny finds a cursor that goes by several names (see FindAny) and
// decodes it with the Theme's Options.
func (t *Theme) LoadAny(names ...string) (*File, error) {
	p, err := t.FindAny(names...)
	if err != nil {
		return nil, err
	}
	return t.load(p)
}

func (t *Theme) load(p string) (*File, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("xcursor: %w", err)
	}
	defer f.Close()
	c, err := Decode(f, t.Options)
	if err != nil {
		return nil, fmt.Errorf("xcursor: %s: %w", p, err)
	}
	return c, nil
}

func validCursorName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\x00")
}

func validThemeName(s string) bool { return validCursorName(s) }

func find(path []string, theme string, names []string, seen map[string]bool, depth int) (string, bool) {
	if !validThemeName(theme) || seen[theme] || depth > MaxInheritDepth {
		return "", false
	}
	seen[theme] = true
	for _, name := range names {
		for _, dir := range path {
			if dir == "" {
				continue
			}
			p := filepath.Join(dir, theme, "cursors", name)
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return p, true
			}
		}
	}
	for _, parent := range inherits(path, theme) {
		if p, ok := find(path, parent, names, seen, depth+1); ok {
			return p, true
		}
	}
	return "", false
}

// inherits returns the themes that theme inherits from, as the first
// index.theme of it on the path with an Inherits line says.
func inherits(path []string, theme string) []string {
	for _, dir := range path {
		if dir == "" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, theme, "index.theme"))
		if err != nil {
			continue // missing or unreadable: try the next directory
		}
		names, ok := parseInherits(io.LimitReader(f, maxIndexSize))
		f.Close()
		if ok {
			return names
		}
	}
	return nil
}

// parseInherits returns the theme names of the first Inherits line, read
// as libXcursor reads it: "Inherits" at the start of a line, in any group,
// then spaces, "=" and names split at commas, semicolons, colons and white
// space. ok is false when there is no such line.
func parseInherits(r io.Reader) (names []string, ok bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), maxIndexSize)
	for sc.Scan() {
		rest, found := strings.CutPrefix(sc.Text(), "Inherits")
		if !found {
			continue
		}
		rest, found = strings.CutPrefix(strings.TrimLeft(rest, " "), "=")
		if !found {
			continue
		}
		return strings.FieldsFunc(rest, func(r rune) bool {
			return strings.ContainsRune(",;: \t\r\n", r)
		}), true
	}
	return nil, false
}
