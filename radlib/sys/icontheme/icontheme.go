package icontheme

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

// MaxInheritDepth is how many levels of index.theme Inherits a lookup
// follows below the theme it starts from.
const MaxInheritDepth = 16

// checkInterval is how long a Theme trusts what it has read before the
// next lookup checks the directories' modification times again.
const checkInterval = 5 * time.Second

// DefaultMaxFileSize is the largest icon file Load reads, in bytes,
// unless Theme.MaxFileSize says otherwise.
const DefaultMaxFileSize = 8 << 20

const (
	maxIndexSize  = 1 << 20 // bytes of index.theme read
	maxSubdirs    = 4096    // subdirectories used per theme
	maxDirEntries = 1 << 17 // files listed per icon directory
	maxDim        = 1 << 14 // largest Size, MinSize, MaxSize, Threshold
	maxScale      = 64      // largest Scale
)

var (
	// ErrNotFound reports an icon that no theme on the path has.
	ErrNotFound = errors.New("icontheme: icon not found")
	// ErrTooLarge reports an icon file over Theme.MaxFileSize.
	ErrTooLarge = errors.New("icontheme: file too large")
)

// extensions in the order the specification tries them.
var extensions = [...]string{".png", ".svg", ".xpm"}

// SearchPath returns the directories that hold icon themes, in lookup
// order: $XDG_DATA_HOME/icons (default ~/.local/share/icons), ~/.icons,
// icons under each of $XDG_DATA_DIRS (default /usr/local/share and
// /usr/share), and /usr/share/pixmaps. Relative XDG entries are ignored,
// as the XDG Base Directory specification asks, and entries that would
// need an unset HOME are left out.
func SearchPath() []string {
	return searchPath(os.Getenv)
}

func searchPath(getenv func(string) string) []string {
	home := getenv("HOME")
	var out []string
	if dh := getenv("XDG_DATA_HOME"); filepath.IsAbs(dh) {
		out = append(out, filepath.Join(dh, "icons"))
	} else if home != "" {
		out = append(out, filepath.Join(home, ".local", "share", "icons"))
	}
	if home != "" {
		out = append(out, filepath.Join(home, ".icons"))
	}
	dd := getenv("XDG_DATA_DIRS")
	if dd == "" {
		dd = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(dd, ":") {
		if filepath.IsAbs(d) {
			out = append(out, filepath.Join(d, "icons"))
		}
	}
	// Not on Windows, where it would be a folder of the current drive.
	if filepath.IsAbs("/usr/share/pixmaps") {
		out = append(out, "/usr/share/pixmaps")
	}
	return out
}

// Theme finds icons in an installed theme. The zero value looks in
// hicolor on SearchPath. A Theme is safe for concurrent use; do not
// change its fields after the first lookup. Lookups hold a lock, so
// concurrent ones run one after another.
type Theme struct {
	// Name is the theme's directory name, such as "Adwaita" or
	// "breeze-dark"; "" means "hicolor".
	Name string
	// Path lists the directories that hold themes; nil means
	// SearchPath() at the first lookup.
	Path []string
	// MaxFileSize is the largest icon file Load reads, in bytes. Zero
	// or negative means DefaultMaxFileSize.
	MaxFileSize int64

	mu sync.Mutex
	c  *cache
}

// Find returns the path of the icon called name for size (in pixels at
// scale 1) and scale (1 for ordinary screens, 2 for double-density
// ones). See the package documentation for the lookup order. It returns
// an error wrapping ErrNotFound when no theme has the icon.
func (t *Theme) Find(name string, size, scale int) (string, error) {
	return t.FindAny([]string{name}, size, scale)
}

// FindAny returns the path of the first of names found, best first: in
// each theme along the lookup order every name is tried before the next
// theme, so the nearest theme wins. It returns an error wrapping
// ErrNotFound when no theme has any of them.
func (t *Theme) FindAny(names []string, size, scale int) (string, error) {
	if size < 1 || size > maxDim || scale < 1 || scale > maxScale {
		return "", fmt.Errorf("icontheme: bad size %d or scale %d", size, scale)
	}
	var valid []string
	for _, n := range names {
		if validName(n) {
			valid = append(valid, n)
		}
	}
	if len(valid) == 0 {
		return "", fmt.Errorf("%w: no valid name in %q", ErrNotFound, names)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.cacheLocked()
	theme := t.Name
	if theme == "" {
		theme = "hicolor"
	}
	seen := map[string]bool{}
	if p, ok := c.findHelper(valid, size, scale, theme, seen, 0); ok {
		return p, nil
	}
	if p, ok := c.findHelper(valid, size, scale, "hicolor", seen, 0); ok {
		return p, nil
	}
	for _, n := range valid {
		for _, base := range c.path {
			if p, ok := c.icon(base, n); ok {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%w: %q in theme %q", ErrNotFound, valid, theme)
}

// Load finds the icon called name (see Find) and returns its contents and
// path; the path's extension (.png, .svg or .xpm) tells the format. A
// file over MaxFileSize gives an error wrapping ErrTooLarge.
func (t *Theme) Load(name string, size, scale int) (data []byte, path string, err error) {
	path, err = t.Find(name, size, scale)
	if err != nil {
		return nil, "", err
	}
	f, err := regfile.Open(path) // it may have been replaced since Find
	if err != nil {
		return nil, "", fmt.Errorf("icontheme: %w", err)
	}
	defer f.Close()
	max := t.MaxFileSize
	if max <= 0 {
		max = DefaultMaxFileSize
	}
	max = min(max, math.MaxInt64-1) // max+1 below
	data, err = io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, "", fmt.Errorf("icontheme: %w", err)
	}
	if int64(len(data)) > max {
		return nil, "", fmt.Errorf("%w: %s", ErrTooLarge, path)
	}
	return data, path, nil
}

// Refresh forgets the index files and directory listings the Theme has
// read, so the next lookup reads the disk again.
func (t *Theme) Refresh() {
	t.mu.Lock()
	t.c = nil
	t.mu.Unlock()
}

func validName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00")
}

// cacheLocked returns the cache, starting over when it is stale.
func (t *Theme) cacheLocked() *cache {
	now := time.Now()
	if t.c != nil && now.Sub(t.c.checked) >= checkInterval {
		if t.c.stale() {
			t.c = nil
		} else {
			t.c.checked = now
		}
	}
	if t.c == nil {
		path := t.Path
		if path == nil {
			path = SearchPath()
		}
		t.c = &cache{path: path, checked: now, themes: map[string]*index{}, dirs: map[string]listing{}, probed: map[string]state{}}
	}
	return t.c
}

type cache struct {
	path    []string
	checked time.Time
	themes  map[string]*index  // by theme name; nil: no index.theme
	dirs    map[string]listing // by directory path
	// The theme folders and index.theme files looked for, there or not.
	probed map[string]state
}

// state is what stale compares of a path; the zero value is nothing there.
type state struct {
	mod  time.Time
	mode fs.FileMode // the type bits
	ok   bool
}

func stateOf(p string) state {
	st, err := os.Stat(p)
	if err != nil {
		return state{}
	}
	return state{st.ModTime(), st.Mode().Type(), true}
}

// listing is the icon file names in one directory and the directory's
// state when it was read.
type listing struct {
	names map[string]struct{}
	mod   time.Time
	ok    bool // the directory existed
}

type index struct {
	parents []string
	subdirs []subdir
}

type dirType int

const (
	threshold dirType = iota
	fixed
	scalable
)

type subdir struct {
	name                                  string
	typ                                   dirType
	size, minSize, maxSize, thresh, scale int
}

func statDir(p string) (time.Time, bool) {
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return time.Time{}, false
	}
	return st.ModTime(), true
}

// stale reports whether a directory or index file the cache used or
// looked for has changed, appeared or gone.
func (c *cache) stale() bool {
	for p, l := range c.dirs {
		if mod, ok := statDir(p); ok != l.ok || !mod.Equal(l.mod) {
			return true
		}
	}
	for p, was := range c.probed {
		if is := stateOf(p); is.ok != was.ok || is.mode != was.mode || !is.mod.Equal(was.mod) {
			return true
		}
	}
	return false
}

// has reports whether dir holds a file called name, listing dir once.
func (c *cache) has(dir, name string) bool {
	l, ok := c.dirs[dir]
	if !ok {
		l = list(dir)
		c.dirs[dir] = l
	}
	_, ok = l.names[name]
	return ok
}

func list(dir string) listing {
	l := listing{}
	l.mod, l.ok = statDir(dir)
	if !l.ok {
		return l
	}
	f, err := os.Open(dir)
	if err != nil {
		return l
	}
	defer f.Close()
	l.names = map[string]struct{}{}
	for len(l.names) < maxDirEntries {
		names, err := f.Readdirnames(1024)
		for _, n := range names {
			if iconFile(n) && len(l.names) < maxDirEntries {
				l.names[n] = struct{}{}
			}
		}
		if err != nil {
			break
		}
	}
	return l
}

func iconFile(n string) bool {
	for _, ext := range extensions {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// theme returns the parsed index.theme of a theme: the first one found
// on the path. It returns nil when there is none.
func (c *cache) theme(name string) *index {
	if ix, ok := c.themes[name]; ok {
		return ix
	}
	var ix *index
	for _, base := range c.path {
		dir := filepath.Join(base, name)
		p := filepath.Join(dir, "index.theme")
		// Before reading, so that a change made meanwhile is seen.
		c.probed[dir], c.probed[p] = stateOf(dir), stateOf(p)
		if ix = readIndex(p); ix != nil {
			break
		}
	}
	c.themes[name] = ix
	return ix
}

func readIndex(p string) *index {
	f, err := regfile.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	df, err := desktopentry.Parse(io.LimitReader(f, maxIndexSize))
	if err != nil {
		return nil
	}
	return parseIndex(df)
}

// parseIndex reads the [Icon Theme] group and the groups of the
// subdirectories it lists. It returns nil without an [Icon Theme] group.
func parseIndex(df *desktopentry.File) *index {
	g := df.Group("Icon Theme")
	if g == nil {
		return nil
	}
	ix := &index{}
	for _, p := range g.Strings("Inherits") {
		for _, p := range strings.Split(p, ",") {
			if p = strings.TrimSpace(p); validName(p) {
				ix.parents = append(ix.parents, p)
			}
		}
	}
	seen := map[string]bool{}
	for _, key := range []string{"Directories", "ScaledDirectories"} {
		for _, d := range g.Strings(key) {
			for _, d := range strings.Split(d, ",") {
				d = strings.TrimSpace(d)
				if len(ix.subdirs) >= maxSubdirs {
					return ix
				}
				if seen[d] || !validSubdir(d) {
					continue
				}
				seen[d] = true
				if s, ok := parseSubdir(df.Group(d)); ok {
					s.name = d
					ix.subdirs = append(ix.subdirs, s)
				}
			}
		}
	}
	return ix
}

// validSubdir accepts relative paths that stay inside the theme.
func validSubdir(d string) bool {
	if d == "" || strings.ContainsAny(d, "\\\x00") || strings.HasPrefix(d, "/") {
		return false
	}
	for _, e := range strings.Split(d, "/") {
		if e == "" || e == "." || e == ".." {
			return false
		}
	}
	return true
}

func parseSubdir(g *desktopentry.Group) (subdir, bool) {
	if g == nil {
		return subdir{}, false
	}
	num := func(key string, def, max int) (int, bool) {
		v, ok := g.Get(key)
		if !ok {
			return def, true
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 || n > max {
			return 0, false
		}
		return n, true
	}
	if _, ok := g.Get("Size"); !ok {
		return subdir{}, false
	}
	s := subdir{typ: threshold}
	var ok [5]bool
	s.size, ok[0] = num("Size", 0, maxDim)
	s.scale, ok[1] = num("Scale", 1, maxScale)
	s.minSize, ok[2] = num("MinSize", s.size, maxDim)
	s.maxSize, ok[3] = num("MaxSize", s.size, maxDim)
	s.thresh, ok[4] = num("Threshold", 2, maxDim)
	for _, b := range ok {
		if !b {
			return subdir{}, false
		}
	}
	if s.size < 1 || s.scale < 1 {
		return subdir{}, false
	}
	switch v, _ := g.Get("Type"); strings.TrimSpace(v) {
	case "Fixed":
		s.typ = fixed
	case "Scalable":
		s.typ = scalable
	}
	return s, true
}

// matches is the specification's DirectoryMatchesSize.
func (s *subdir) matches(size, scale int) bool {
	if s.scale != scale {
		return false
	}
	switch s.typ {
	case fixed:
		return s.size == size
	case scalable:
		return s.minSize <= size && size <= s.maxSize
	}
	return s.size-s.thresh <= size && size <= s.size+s.thresh
}

// distance is the specification's DirectorySizeDistance, with the
// Threshold case corrected as GTK and Qt do (Size±Threshold, not
// MinSize and MaxSize).
func (s *subdir) distance(size, scale int) int {
	want := size * scale
	lo, hi := s.size, s.size
	switch s.typ {
	case scalable:
		lo, hi = s.minSize, s.maxSize
	case threshold:
		lo, hi = s.size-s.thresh, s.size+s.thresh
	}
	lo, hi = lo*s.scale, hi*s.scale
	switch {
	case want < lo:
		return lo - want
	case want > hi:
		return want - hi
	}
	return 0
}

// findHelper is the specification's FindBestIconHelper: the names in
// theme, then in its parents.
func (c *cache) findHelper(names []string, size, scale int, theme string, seen map[string]bool, depth int) (string, bool) {
	if !validName(theme) || seen[theme] || depth > MaxInheritDepth {
		return "", false
	}
	seen[theme] = true
	ix := c.theme(theme)
	if ix == nil {
		return "", false
	}
	for _, n := range names {
		if p, ok := c.lookup(ix, theme, n, size, scale); ok {
			return p, true
		}
	}
	for _, parent := range ix.parents {
		if p, ok := c.findHelper(names, size, scale, parent, seen, depth+1); ok {
			return p, true
		}
	}
	return "", false
}

// lookup is the specification's LookupIcon: an exact match first, else
// the closest size. Unlike the specification, and like GTK and KDE, the
// closest size is first looked for among the directories whose icons need
// no enlarging (see fits): a larger icon shrunk looks better than a
// smaller one stretched, even when the smaller one is nearer.
func (c *cache) lookup(ix *index, theme, name string, size, scale int) (string, bool) {
	for i := range ix.subdirs {
		s := &ix.subdirs[i]
		if !s.matches(size, scale) {
			continue
		}
		if p, ok := c.inSubdir(theme, s.name, name); ok {
			return p, true
		}
	}
	best := ""
	var bestSub *subdir
	for i := range ix.subdirs {
		s := &ix.subdirs[i]
		if bestSub != nil && !s.beats(bestSub, size, scale) {
			continue
		}
		if p, ok := c.inSubdir(theme, s.name, name); ok {
			best, bestSub = p, s
		}
	}
	return best, bestSub != nil
}

// beats reports whether s is taken over t, listed before it, when no
// directory matches exactly: one that fits (see fits), then the nearer
// one, then one of the wanted scale, then one whose Size is at least the
// wanted size. Otherwise the one listed first stays.
func (s *subdir) beats(t *subdir, size, scale int) bool {
	if fit := s.fits(size, scale); fit != t.fits(size, scale) {
		return fit
	}
	d, td := s.distance(size, scale), t.distance(size, scale)
	if d != td {
		return d < td
	}
	if d == 0 {
		return false
	}
	if (s.scale == scale) != (t.scale == scale) {
		return s.scale == scale
	}
	return s.size >= size && t.size < size
}

// fits reports whether the directory's icons serve the wanted size without
// being enlarged: they have as many pixels, and are not for a higher scale
// than wanted (a 16@2 icon has 32 pixels but the drawing of a 16 one).
func (s *subdir) fits(size, scale int) bool {
	return s.scale <= scale && s.largest() >= size*scale
}

// largest is the most device pixels the directory's icons are meant for.
func (s *subdir) largest() int {
	n := s.size
	switch s.typ {
	case scalable:
		n = s.maxSize
	case threshold:
		n = s.size + s.thresh
	}
	return n * s.scale
}

func (c *cache) inSubdir(theme, sub, name string) (string, bool) {
	for _, base := range c.path {
		if p, ok := c.icon(filepath.Join(base, theme, filepath.FromSlash(sub)), name); ok {
			return p, true
		}
	}
	return "", false
}

// icon returns the icon file called name in dir. A listed name that is a
// folder, a link to nothing or anything else that is not a file does not
// hide the next extension.
func (c *cache) icon(dir, name string) (string, bool) {
	for _, ext := range extensions {
		if !c.has(dir, name+ext) {
			continue
		}
		p := filepath.Join(dir, name+ext)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}
