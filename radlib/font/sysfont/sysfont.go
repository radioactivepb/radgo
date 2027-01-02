// Package sysfont finds the fonts installed on the system: it scans the
// platform's font directories, reads each font's names, style and kind
// (monospaced, coloured, variable: see sfnt.Info) without loading its
// glyphs, and matches requests by family, weight and slant. Index finds
// the fonts that contain a character, for fallback.
//
// On Linux and the BSDs it follows the user's font settings, read once
// per process with font/fontconfig (no cgo, no programs run): Dirs adds
// the directories fontconfig's configuration names, Scan with no
// arguments leaves out the files it rejects, and Preferred, SansSerif
// and Monospace put the fonts chosen in the desktop's settings and in
// fontconfig's configuration first. On macOS and Windows it looks in the
// platform's font directories and uses built-in preference lists. On
// Windows, Scan with no arguments also reads the font files that the
// registry lists elsewhere, such as those app packages share.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package sysfont

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/internal/sfnthook"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Font is one installed font face.
type Font struct {
	Path  string // file holding the font
	Index int    // index within a collection (.ttc/.otc), else 0
	sfnt.Info
	// others holds the family names that are not Info.Family (localized
	// ones, and the longer one of a style such as "Inter Display Black"),
	// each followed by a NUL; a string so that Fonts stay comparable.
	others string
	// registered marks a file found only in the system's list of fonts.
	registered bool
	// width is the OS/2 width class: 1 to 9, 5 is normal, 0 not known.
	width uint8
}

// Dirs returns the font directories for the running platform, most
// specific (per-user) first. On Linux and the BSDs the directories the
// user's fontconfig configuration names (<dir>) follow the default ones;
// the first call in a process reads that configuration (files only, no
// D-Bus), as Scan with no dirs does.
func Dirs() []string {
	dirs := dirsFor(runtime.GOOS, os.Getenv)
	if usesFontconfig(runtime.GOOS) {
		for _, d := range userConfig().Dirs() {
			if !slices.Contains(dirs, d) {
				dirs = append(dirs, d)
			}
		}
	}
	return dirs
}

func dirsFor(goos string, getenv func(string) string) []string {
	home := getenv("HOME")
	var dirs []string
	add := func(d ...string) {
		for _, p := range d {
			if p != "" && filepath.IsAbs(p) && !slices.Contains(dirs, p) {
				dirs = append(dirs, p)
			}
		}
	}
	switch goos {
	case "darwin", "ios":
		if home != "" {
			add(filepath.Join(home, "Library/Fonts"))
		}
		add("/Library/Fonts", "/System/Library/Fonts", "/Network/Library/Fonts")
	case "windows":
		if la := getenv("LOCALAPPDATA"); la != "" {
			add(filepath.Join(la, `Microsoft\Windows\Fonts`))
		}
		if wd := getenv("WINDIR"); wd != "" {
			add(filepath.Join(wd, "Fonts"))
		}
	default:
		data := getenv("XDG_DATA_HOME")
		if data == "" && home != "" {
			data = filepath.Join(home, ".local/share")
		}
		if data != "" {
			add(filepath.Join(data, "fonts"))
		}
		if home != "" {
			add(filepath.Join(home, ".fonts"))
		}
		sys := getenv("XDG_DATA_DIRS")
		if sys == "" {
			sys = "/usr/local/share:/usr/share"
		}
		for _, d := range filepath.SplitList(sys) {
			if d != "" {
				add(filepath.Join(d, "fonts"))
			}
		}
	}
	return dirs
}

// Scan walks dirs (Dirs() when none are given) and returns every font it
// can read, sorted by family and then by weight. With no dirs given it
// also leaves out the files the user's fontconfig configuration rejects
// (<selectfont><rejectfont><glob>) on Linux and the BSDs. On Windows, with
// no dirs given, it also reads the font files that the registry names by
// full path, outside the font directories: fonts installed from elsewhere,
// and those app packages share with other programs (Windows Terminal's
// Cascadia Code, say). Where such a file and one in a font directory hold
// the same face, the one in the directory comes first. Like fontconfig, it
// follows symbolic links to files and directories (a directory reached
// twice, as through a link loop, is read once, and a file reached through
// several links is listed once). It reads files with a font extension
// except FIFOs, devices and sockets, which are skipped, not opened (on
// Unix files are opened non-blocking and checked again, so a FIFO swapped
// in during the scan cannot block it); on Windows it follows junctions
// and reads reparse-point files such as OneDrive placeholders.
// Unreadable files and directories are skipped. Scan descends at most 64
// directories and reads at most 100,000 directory entries below each
// directory given, so a font directory linked to / ends; past that limit,
// which fonts are found depends on the order the system lists entries in.
func Scan(dirs ...string) []Font {
	s := scanner{files: map[string]bool{}, dirs: map[string]bool{}}
	all := len(dirs) == 0
	if all {
		dirs = Dirs()
		if usesFontconfig(runtime.GOOS) {
			s.reject = userConfig().Rejected
		}
	}
	for _, root := range dirs {
		s.left = maxEntries
		s.walk(root, 0)
	}
	if all {
		for _, path := range registeredFiles() {
			s.registered(path)
		}
	}
	out := readFiles(s.found)
	slices.SortStableFunc(out, func(a, b Font) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Family), strings.ToLower(b.Family)),
			cmp.Compare(a.Style.Weight, b.Style.Weight),
			cmpBool(a.Style.Italic, b.Style.Italic),
			cmpBool(a.registered, b.registered),
			strings.Compare(a.Path, b.Path),
			cmp.Compare(a.Index, b.Index),
		)
	})
	if all && (usesFontconfig(runtime.GOOS) || runtime.GOOS == "windows") {
		// For Preferred. The caller may change out.
		installed.Store(NewIndex(slices.Clone(out), nil))
	}
	return out
}

// maxDepth bounds how deep Scan descends below each directory it is given.
const maxDepth = 64

// maxEntries bounds the directory entries Scan reads below each directory
// it is given, so that a font directory linked to / does not walk the
// whole filesystem. A variable for tests.
var maxEntries = 100_000

type scanner struct {
	files, dirs map[string]bool // real paths already read
	left        int             // entries the current root may still read
	reject      func(path string) bool
	found       []fontFile // to read, in the order found
}

// fontFile is a file that Scan found.
type fontFile struct {
	path       string
	registered bool // see Font
}

// maxReaders bounds the font files read at a time.
const maxReaders = 8

// readFiles returns the fonts in files, in their order.
func readFiles(files []fontFile) []Font {
	fonts := make([][]Font, len(files))
	parallel(len(files), func(i int) {
		fonts[i] = readFile(files[i].path)
		for k := range fonts[i] {
			fonts[i][k].registered = files[i].registered
		}
	})
	return slices.Concat(fonts...)
}

// parallel calls f for each number below n, from several goroutines where
// n is not small, and returns when all calls have. f reads a font file: a
// program's first picture waits for those.
func parallel(n int, f func(i int)) {
	var next atomic.Int64
	work := func() {
		for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
			f(i)
		}
	}
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), maxReaders, n/8+1) - 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work()
		}()
	}
	work()
	wg.Wait()
}

// readDir reads at most s.left entries of dir, sorted by name, and
// charges them to the root's budget.
func (s *scanner) readDir(dir string) []fs.DirEntry {
	d, err := openFont(dir) // non-blocking, should dir be a FIFO
	if err != nil {
		return nil
	}
	defer d.Close()
	var entries []fs.DirEntry
	for s.left > 0 {
		batch, err := d.ReadDir(min(s.left, 1024))
		entries = append(entries, batch...)
		s.left -= len(batch)
		if err != nil {
			break // io.EOF, or not a directory
		}
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries
}

func (s *scanner) walk(dir string, depth int) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || s.dirs[real] || depth > maxDepth {
		return
	}
	s.dirs[real] = true
	for _, e := range s.readDir(dir) {
		path := filepath.Join(dir, e.Name())
		mode := e.Type()
		linked := mode&(fs.ModeSymlink|fs.ModeIrregular) != 0
		if linked {
			// Links, and on Windows junctions and other reparse points
			// (reported as irregular since Go 1.23), are followed.
			fi, err := os.Stat(path)
			if err != nil {
				continue // dangling link
			}
			mode = fi.Mode().Type()
		}
		switch {
		case mode.IsDir():
			s.walk(path, depth+1)
		case readable(mode) && isFontFile(path):
			real := filepath.Join(real, e.Name())
			if linked {
				if real, err = filepath.EvalSymlinks(path); err != nil {
					continue
				}
			}
			if s.files[real] {
				continue
			}
			if s.reject != nil && (s.reject(path) || s.reject(real)) {
				continue
			}
			s.files[real] = true
			s.found = append(s.found, fontFile{path: path})
		}
	}
}

// registered reads a font file that the system lists by its path, unless
// it was read already. A path that isn't a full one names a file in a font
// directory. A network share is left alone, with either slash: its server
// may be gone.
func (s *scanner) registered(path string) {
	if !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") || !isFontFile(path) {
		return
	}
	// The fonts a user installed are listed too and were read with their
	// folder: they need no second walk up the path.
	if s.files[filepath.Clean(path)] {
		return
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		// Windows doesn't let the folders above an app package's files be
		// listed, which this needs, though it lets the files be read.
		real = filepath.Clean(path)
	}
	if s.files[real] {
		return
	}
	// Not there any more: the list outlives an app's update.
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() && fi.Mode()&fs.ModeIrregular == 0 {
		return
	}
	s.files[real] = true
	s.found = append(s.found, fontFile{path: path, registered: true})
}

// readable reports whether a file of this mode may be read as a font:
// anything but a FIFO, device or socket, which can block or never end.
// Irregular files are read: on Windows, OneDrive placeholders and other
// reparse points that hold ordinary data report ModeIrregular.
func readable(m fs.FileMode) bool {
	return m&(fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeSocket) == 0
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func isFontFile(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

// readFile returns every font in the file at path.
func readFile(path string) []Font {
	f, err := openFont(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.IsDir() || !readable(fi.Mode()) {
		return nil
	}
	var out []Font
	read := func(i int) (n int) {
		v, others, width, n, err := sfnthook.ReadInfo(f, i)
		info, _ := v.(sfnt.Info)
		if err == nil && info.Family != "" {
			font := Font{Path: path, Index: i, Info: info, width: width}
			if len(others) > 0 {
				font.others = strings.Join(others, "\x00") + "\x00"
			}
			out = append(out, font)
		}
		return n
	}
	n := read(0)
	for i := 1; i < n && i < 256; i++ {
		read(i)
	}
	return out
}

// Families returns the distinct family names in fonts, in order.
func Families(fonts []Font) []string {
	var out []string
	for _, f := range fonts {
		if n := len(out); n == 0 || !strings.EqualFold(out[n-1], f.Family) {
			out = append(out, f.Family)
		}
	}
	return out
}

// Match returns the font of the first family in families that is
// installed, choosing the face closest to weight (400 is regular, 700
// bold) and italic.
//
// A variable font with a weight axis (MaxWeight above 0) has every weight
// from MinWeight to MaxWeight: it is as close to weight as the nearest of
// them. Draw the Font that Match returns at weight, with
// sfnt.Font.Instance(map[string]float64{"wght": float64(weight)}) (or
// radui/text.Font.Instance); as it is, it has its default weight,
// Style.Weight. Among equally close faces one that is that close without
// its axis comes first, so a static Regular or Bold is chosen over a
// variable font whose default is another weight. A program that cannot
// draw other weights can set MinWeight and MaxWeight to 0 in its copy of
// fonts, and match by default weights only.
//
// A condensed or expanded face is chosen only where the family has no face
// of normal width that is about as close.
//
// As in fontconfig, family names compare
// case-insensitively and without their spaces ("DejaVuSans" is "DejaVu
// Sans"). Where no font's Family is the name, fonts that Scan found
// under it as another family name match: a name in another language, or
// the longer name of a style, such as "Inter Display Black".
func Match(fonts []Font, families []string, weight int, italic bool) (Font, bool) {
	var cand []int
	for _, fam := range families {
		cand = cand[:0]
		for i := range fonts {
			if sameName(fonts[i].Family, fam) {
				cand = append(cand, i)
			}
		}
		if len(cand) == 0 {
			for i := range fonts {
				if fonts[i].hasOther(fam) {
					cand = append(cand, i)
				}
			}
		}
		if i := closest(fonts, cand, weight, italic); i >= 0 {
			return fonts[i], true
		}
	}
	return Font{}, false
}

// hasOther reports whether name is one of f's other family names.
func (f *Font) hasOther(name string) bool {
	for rest := f.others; rest != ""; {
		var other string
		other, rest, _ = strings.Cut(rest, "\x00")
		if sameName(other, name) {
			return true
		}
	}
	return false
}

// sameName reports whether two family names are the same but for case
// and spaces: whether foldKey gives them one key, without allocating. A
// name of only spaces, or "", is the same as none.
func sameName(a, b string) bool {
	i, j, letters := 0, 0, false
	for {
		for i < len(a) && a[i] == ' ' {
			i++
		}
		for j < len(b) && b[j] == ' ' {
			j++
		}
		if i == len(a) || j == len(b) {
			return letters && i == len(a) && j == len(b)
		}
		letters = true
		if ca, cb := a[i], b[j]; ca < utf8.RuneSelf && cb < utf8.RuneSelf {
			if ca != cb && foldRune(rune(ca)) != foldRune(rune(cb)) {
				return false
			}
			i, j = i+1, j+1
			continue
		}
		ra, na := utf8.DecodeRuneInString(a[i:])
		rb, nb := utf8.DecodeRuneInString(b[j:])
		if ra != rb && foldRune(ra) != foldRune(rb) {
			return false
		}
		i, j = i+na, j+nb
	}
}

// foldRune returns the smallest rune of r's simple case folding orbit.
func foldRune(r rune) rune {
	if r < utf8.RuneSelf { // an ASCII letter's is its upper case form
		if 'a' <= r && r <= 'z' {
			r -= 'a' - 'A'
		}
		return r
	}
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		m = min(m, f)
	}
	return m
}

// closest returns the index, from cand, of the font closest to weight
// and italic (the first of equally close ones), or -1 if cand is empty.
//
// A variable font is as close as the nearest weight of its axis. Of two
// equally close faces the one that needs less of its axis to be so is
// closer: a static face needs none, nor does a variable one asked for its
// default weight, so their order stays what it is without the axis.
func closest(fonts []Font, cand []int, weight int, italic bool) int {
	best, bestScore, bestAxis := -1, 0, 0
	for _, i := range cand {
		f := fonts[i]
		score := abs(f.Style.Weight - weight)
		axis := 0 // how much of the distance the axis takes away
		if f.MaxWeight > 0 {
			near := abs(min(max(weight, f.MinWeight), f.MaxWeight) - weight)
			axis, score = max(score-near, 0), min(score, near)
		}
		if f.Style.Italic != italic {
			score += 10000
		}
		if f.otherWidth() {
			score += 500
		}
		if best < 0 || score < bestScore || score == bestScore && axis < bestAxis {
			best, bestScore, bestAxis = i, score, axis
		}
	}
	return best
}

// otherWidth reports whether f is a condensed or expanded face, such as
// Arial Narrow, whose family is Arial. Not every font has its width in the
// OS/2 table, so the name of its style counts too.
func (f *Font) otherWidth() bool {
	if f.width != 0 && f.width != 5 {
		return true
	}
	style := strings.ToLower(f.Subfamily)
	for _, w := range []string{"condensed", "narrow", "compressed", "expanded", "extended"} {
		if strings.Contains(style, w) {
			return true
		}
	}
	return false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// SansSerif lists sans-serif UI families for the running platform, in
// order of preference. Pass it to Match to pick a default UI font. It is
// Preferred("system-ui", ""): on Linux and the BSDs the UI font chosen in
// the desktop's settings and fontconfig's choices come first, then
// common families; on macOS and Windows, common families.
//
// First-call cost on Linux and the BSDs: the first call in a process
// reads the fontconfig configuration (bounded, see font/fontconfig) and
// connects to the D-Bus session bus to ask the settings portal, which
// can wait up to 2 seconds when the bus or portal does not answer. Later
// calls use what was read. Where Scan has not run yet, the call scans the
// fonts too (see Preferred). Call it off the UI thread at start if that
// matters.
func SansSerif() []string { return Preferred("system-ui", "") }

// Monospace lists monospace families for the running platform, in order
// of preference. It is Preferred("monospace", ""): on Linux and the BSDs
// the desktop's monospace font and fontconfig's choices come first, and
// its first call in a process has the cost SansSerif's has. On Windows it
// has Cascadia Mono only from a font directory, and its first call scans
// the fonts where Scan has not run yet.
func Monospace() []string { return Preferred("monospace", "") }

func sansFor(goos string) []string {
	switch goos {
	case "darwin", "ios":
		return []string{"Helvetica Neue", "Helvetica", "Arial", "Lucida Grande", "Geneva"}
	case "windows":
		return []string{"Segoe UI", "Tahoma", "Arial"}
	}
	return []string{"Noto Sans", "Cantarell", "Inter", "DejaVu Sans", "Liberation Sans",
		"Ubuntu", "Open Sans", "Roboto", "Fira Sans", "Source Sans 3", "FreeSans", "Arial"}
}

const cascadiaMono = "Cascadia Mono"

func monoFor(goos string) []string {
	switch goos {
	case "darwin", "ios":
		return []string{"Menlo", "Monaco", "Courier New"}
	case "windows":
		// Cascadia Mono only from a font directory: see Preferred.
		return []string{cascadiaMono, "Consolas", "Courier New"}
	}
	return []string{"Noto Sans Mono", "DejaVu Sans Mono", "Liberation Mono", "Source Code Pro",
		"Fira Mono", "Ubuntu Mono", "Hack", "JetBrains Mono", "FreeMono"}
}
