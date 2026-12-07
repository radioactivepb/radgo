// Package sysfont finds the fonts installed on the system: it scans the
// platform's font directories, reads each font's names and style without
// loading its glyphs, and matches requests by family, weight and slant.
//
// It does not read fontconfig configuration; it looks in the directories
// fontconfig and macOS use by default.
package sysfont

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// Font is one installed font face.
type Font struct {
	Path  string // file holding the font
	Index int    // index within a collection (.ttc/.otc), else 0
	sfnt.Info
}

// Dirs returns the default font directories for the running platform,
// most specific (per-user) first.
func Dirs() []string { return dirsFor(runtime.GOOS, os.Getenv) }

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
// can read, sorted by family and then by weight. Unreadable files and
// directories are skipped.
func Scan(dirs ...string) []Font {
	if len(dirs) == 0 {
		dirs = Dirs()
	}
	var out []Font
	seen := map[string]bool{}
	for _, root := range dirs {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !isFontFile(path) {
				return nil
			}
			real, err := filepath.EvalSymlinks(path)
			if err != nil || seen[real] {
				return nil
			}
			seen[real] = true
			out = append(out, readFile(path)...)
			return nil
		})
	}
	slices.SortStableFunc(out, func(a, b Font) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Family), strings.ToLower(b.Family)),
			cmp.Compare(a.Style.Weight, b.Style.Weight),
			cmpBool(a.Style.Italic, b.Style.Italic),
			strings.Compare(a.Path, b.Path),
			cmp.Compare(a.Index, b.Index),
		)
	})
	return out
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
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Font
	info, n, err := sfnt.ReadInfo(f, 0)
	if err == nil && info.Family != "" {
		out = append(out, Font{Path: path, Info: info})
	}
	for i := 1; i < n && i < 256; i++ {
		info, _, err := sfnt.ReadInfo(f, i)
		if err == nil && info.Family != "" {
			out = append(out, Font{Path: path, Index: i, Info: info})
		}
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
// bold) and italic. Family names compare case-insensitively.
func Match(fonts []Font, families []string, weight int, italic bool) (Font, bool) {
	for _, fam := range families {
		best, bestScore := -1, 0
		for i, f := range fonts {
			if !strings.EqualFold(f.Family, fam) {
				continue
			}
			score := abs(f.Style.Weight - weight)
			if f.Style.Italic != italic {
				score += 10000
			}
			// Prefer glyf outlines and regular widths when otherwise tied.
			if strings.Contains(strings.ToLower(f.Subfamily), "condensed") ||
				strings.Contains(strings.ToLower(f.Subfamily), "expanded") {
				score += 500
			}
			if best < 0 || score < bestScore {
				best, bestScore = i, score
			}
		}
		if best >= 0 {
			return fonts[best], true
		}
	}
	return Font{}, false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// SansSerif lists common sans-serif UI families for the running platform,
// in order of preference. Pass it to Match to pick a default UI font.
func SansSerif() []string { return sansFor(runtime.GOOS) }

// Monospace lists common monospace families for the running platform.
func Monospace() []string { return monoFor(runtime.GOOS) }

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

func monoFor(goos string) []string {
	switch goos {
	case "darwin", "ios":
		return []string{"Menlo", "Monaco", "Courier New"}
	case "windows":
		return []string{"Cascadia Mono", "Consolas", "Courier New"}
	}
	return []string{"Noto Sans Mono", "DejaVu Sans Mono", "Liberation Mono", "Source Code Pro",
		"Fira Mono", "Ubuntu Mono", "Hack", "JetBrains Mono", "FreeMono"}
}
