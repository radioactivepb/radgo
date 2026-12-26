package icontheme

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

// iconthemeFiles writes files (relative path to content) under root.
func iconthemeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, data := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const iconthemeHicolor = `[Icon Theme]
Name=Hicolor
Directories=16x16/apps,48x48/apps,scalable/apps

[16x16/apps]
Size=16
Type=Threshold

[48x48/apps]
Size=48
Type=Threshold

[scalable/apps]
Size=128
MinSize=8
MaxSize=512
Type=Scalable
`

// iconthemeRel finds name and returns its path relative to root.
func iconthemeRel(t *testing.T, th *Theme, root, name string, size, scale int) string {
	t.Helper()
	p, err := th.Find(name, size, scale)
	if err != nil {
		t.Fatalf("Find(%q, %d, %d): %v", name, size, scale, err)
	}
	r, err := filepath.Rel(root, p)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(r)
}

func TestIconthemeSizes(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme": `[Icon Theme]
Name=Hicolor
Directories=16x16/apps,22x22/apps,32x32/apps,48x48/apps,scalable/apps
ScaledDirectories=32x32@2/apps

[16x16/apps]
Size=16
Type=Fixed

[22x22/apps]
Size=22
Type=Fixed

[32x32/apps]
Size=32
Type=Threshold
Threshold=4

[32x32@2/apps]
Size=32
Scale=2
Type=Fixed

[48x48/apps]
Size=48
Type=Fixed

[scalable/apps]
Size=48
MinSize=40
MaxSize=256
Type=Scalable
`,
		"hicolor/16x16/apps/a.png":    "",
		"hicolor/16x16/apps/a.svg":    "",
		"hicolor/22x22/apps/a.png":    "",
		"hicolor/32x32/apps/a.png":    "",
		"hicolor/32x32@2/apps/a.png":  "",
		"hicolor/48x48/apps/a.png":    "",
		"hicolor/scalable/apps/a.svg": "",
		"hicolor/16x16/apps/b.svg":    "",
		"hicolor/16x16/apps/b.xpm":    "",
		"hicolor/48x48/apps/c.png":    "",
		"hicolor/16x16/apps/c.png":    "",
		"hicolor/scalable/apps/d.svg": "",
		"hicolor/22x22/apps/e.png":    "",
		"hicolor/48x48/apps/e.png":    "",
	})
	th := &Theme{Path: []string{root}}
	for _, c := range []struct {
		name        string
		size, scale int
		want        string
	}{
		{"a", 16, 1, "hicolor/16x16/apps/a.png"},     // exact, png before svg
		{"a", 22, 1, "hicolor/22x22/apps/a.png"},     // exact Fixed
		{"a", 30, 1, "hicolor/32x32/apps/a.png"},     // within Threshold
		{"a", 32, 2, "hicolor/32x32@2/apps/a.png"},   // Scale must match
		{"a", 128, 1, "hicolor/scalable/apps/a.svg"}, // Scalable range
		{"b", 16, 1, "hicolor/16x16/apps/b.svg"},     // svg before xpm
		{"c", 24, 1, "hicolor/48x48/apps/c.png"},     // shrink 48 rather than enlarge 16
		{"c", 40, 1, "hicolor/48x48/apps/c.png"},     // closest: 8 from 48
		{"d", 16, 1, "hicolor/scalable/apps/d.svg"},  // only one
		{"d", 20, 2, "hicolor/scalable/apps/d.svg"},  // scale 2 in scale-1 dir
		{"e", 35, 1, "hicolor/48x48/apps/e.png"},     // shrink 48 rather than enlarge 22
		{"a", 64, 2, "hicolor/scalable/apps/a.svg"},  // no scale-2 match: distance 0 at 128
	} {
		if got := iconthemeRel(t, th, root, c.name, c.size, c.scale); got != c.want {
			t.Errorf("Find(%q, %d, %d) = %s, want %s", c.name, c.size, c.scale, got, c.want)
		}
	}
}

func TestIconthemeDistance(t *testing.T) {
	for _, c := range []struct {
		s           subdir
		size, scale int
		match       bool
		dist        int
	}{
		{subdir{typ: fixed, size: 16, scale: 1}, 16, 1, true, 0},
		{subdir{typ: fixed, size: 16, scale: 1}, 16, 2, false, 16},
		{subdir{typ: fixed, size: 16, scale: 2}, 16, 2, true, 0},
		{subdir{typ: fixed, size: 16, scale: 2}, 32, 1, false, 0},
		{subdir{typ: scalable, size: 48, minSize: 8, maxSize: 64, scale: 1}, 100, 1, false, 36},
		{subdir{typ: scalable, size: 48, minSize: 8, maxSize: 64, scale: 1}, 4, 1, false, 4},
		{subdir{typ: threshold, size: 32, thresh: 2, scale: 1}, 34, 1, true, 0},
		{subdir{typ: threshold, size: 32, thresh: 2, scale: 1}, 35, 1, false, 1},
		{subdir{typ: threshold, size: 32, thresh: 2, scale: 1}, 20, 1, false, 10},
		{subdir{typ: threshold, size: 32, thresh: 2, scale: 2}, 20, 2, false, 20},
	} {
		if m := c.s.matches(c.size, c.scale); m != c.match {
			t.Errorf("%+v matches(%d,%d) = %v", c.s, c.size, c.scale, m)
		}
		if d := c.s.distance(c.size, c.scale); d != c.dist {
			t.Errorf("%+v distance(%d,%d) = %d, want %d", c.s, c.size, c.scale, d, c.dist)
		}
	}
}

// TestIconthemeNoExactSize has the choices GTK 4.14 and KDE Frameworks
// 5.115 make over installed hicolor and Breeze themes when no directory
// matches: they shrink a larger icon rather than enlarge a nearer smaller
// one.
func TestIconthemeNoExactSize(t *testing.T) {
	root := t.TempDir()
	dirs := []string{"16", "16@2", "16@3", "22", "32", "48", "64", "128"}
	index := "[Icon Theme]\nDirectories=" + strings.Join(dirs, ",") + "\n"
	files := map[string]string{}
	for _, d := range dirs {
		size, scale, ok := strings.Cut(d, "@")
		if !ok {
			scale = "1"
		}
		index += "[" + d + "]\nSize=" + size + "\nScale=" + scale + "\n"
	}
	// vlc: hicolor's 16 and 32, asked for 22 (4 above 16's range, 8
	// below 32's).
	files["hicolor/16/vlc.png"], files["hicolor/32/vlc.png"] = "", ""
	// kwalletmanager: 72 pixels are as near 64 as 128.
	files["hicolor/64/wallet.png"], files["hicolor/128/wallet.png"] = "", ""
	// kmymoney in Breeze: the 16@2 icon is drawn for 16, not for 22.
	files["hicolor/16@2/money.svg"], files["hicolor/48/money.svg"] = "", ""
	// 24@2: the 16@3 icon has exactly 48 pixels but is drawn for 16.
	files["hicolor/16@3/folder.svg"], files["hicolor/64/folder.svg"] = "", ""
	// Both large enough: the one of the wanted scale or lower.
	files["hicolor/16@3/x.svg"], files["hicolor/22/x.svg"] = "", ""
	// actions in Breeze: 16@2 has 32 pixels, but 24 is nearest to the
	// drawing made for 22.
	files["hicolor/16@2/open.svg"], files["hicolor/22/open.svg"] = "", ""
	// Nothing large enough: the largest.
	files["hicolor/16/small.svg"], files["hicolor/16@3/small.svg"] = "", ""
	files["hicolor/index.theme"] = index
	iconthemeFiles(t, root, files)
	th := &Theme{Path: []string{root}}
	for _, c := range []struct {
		name        string
		size, scale int
		want        string
	}{
		{"vlc", 22, 1, "hicolor/32/vlc.png"},
		{"vlc", 24, 1, "hicolor/32/vlc.png"},
		{"wallet", 24, 3, "hicolor/128/wallet.png"},
		{"money", 22, 1, "hicolor/48/money.svg"},
		{"open", 25, 1, "hicolor/22/open.svg"},
		{"folder", 24, 2, "hicolor/64/folder.svg"},
		{"x", 20, 1, "hicolor/22/x.svg"},
		{"small", 64, 1, "hicolor/16@3/small.svg"},
	} {
		if got := iconthemeRel(t, th, root, c.name, c.size, c.scale); got != c.want {
			t.Errorf("Find(%q, %d, %d) = %s, want %s", c.name, c.size, c.scale, got, c.want)
		}
	}
}

func TestIconthemeInherits(t *testing.T) {
	root := t.TempDir()
	one := `[Icon Theme]
Inherits=%s
Directories=48

[48]
Size=48
`
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme":         iconthemeHicolor,
		"hicolor/48x48/apps/only.png": "",
		"hicolor/48x48/apps/all.png":  "",
		"Child/index.theme":           strings.Replace(one, "%s", "Mid,Other", 1),
		"Child/48/generic.png":        "",
		"Mid/index.theme":             strings.Replace(one, "%s", "Base", 1),
		"Mid/48/specific.png":         "",
		"Mid/48/all.png":              "",
		"Base/index.theme":            strings.Replace(one, "%s", "Child", 1), // cycle
		"Base/48/deep.png":            "",
		"Other/index.theme":           strings.Replace(one, "%s", "", 1),
		"Other/48/deep.png":           "",
		"Other/48/other.png":          "",
	})
	th := &Theme{Name: "Child", Path: []string{root}}
	for name, want := range map[string]string{
		"generic":  "Child/48/generic.png",
		"specific": "Mid/48/specific.png",
		"deep":     "Base/48/deep.png", // depth first: Mid, Base before Other
		"other":    "Other/48/other.png",
		"only":     "hicolor/48x48/apps/only.png",
		"all":      "Mid/48/all.png",
	} {
		if got := iconthemeRel(t, th, root, name, 48, 1); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	// The nearest theme wins over the order of names.
	p, err := th.FindAny([]string{"specific", "generic"}, 48, 1)
	if err != nil || !strings.HasSuffix(filepath.ToSlash(p), "Child/48/generic.png") {
		t.Errorf("FindAny = %q, %v", p, err)
	}
	p, err = th.FindAny([]string{"nope", "", "../x", "specific"}, 48, 1)
	if err != nil || !strings.HasSuffix(filepath.ToSlash(p), "Mid/48/specific.png") {
		t.Errorf("FindAny = %q, %v", p, err)
	}
	if _, err := th.Find("missing", 48, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	// A theme that isn't installed falls back to hicolor.
	if got := iconthemeRel(t, &Theme{Name: "Gone", Path: []string{root}}, root, "only", 16, 1); got != "hicolor/48x48/apps/only.png" {
		t.Errorf("uninstalled theme: %s", got)
	}
	// A bad theme name is not used as a path.
	if got := iconthemeRel(t, &Theme{Name: "../hicolor", Path: []string{root}}, root, "only", 16, 1); got != "hicolor/48x48/apps/only.png" {
		t.Errorf("bad theme name: %s", got)
	}
}

func TestIconthemeSearchPathOrder(t *testing.T) {
	user, sys, pix := t.TempDir(), t.TempDir(), t.TempDir()
	iconthemeFiles(t, sys, map[string]string{
		"hicolor/index.theme":          iconthemeHicolor,
		"hicolor/48x48/apps/both.png":  "",
		"hicolor/48x48/apps/sys.png":   "",
		"hicolor/16x16/apps/small.png": "",
	})
	// The user's copy has no index.theme: the system one describes the
	// theme, and the user's directories are searched first.
	iconthemeFiles(t, user, map[string]string{
		"hicolor/48x48/apps/both.png":    "",
		"hicolor/scalable/apps/user.svg": "",
		"Theme/index.theme":              "[Icon Theme]\nDirectories=x\n[x]\nSize=48\n",
	})
	iconthemeFiles(t, pix, map[string]string{"loose.xpm": "", "loose2.png": "", "sys.png": ""})
	th := &Theme{Name: "Theme", Path: []string{user, sys, pix}}
	for name, want := range map[string]string{
		"both":   filepath.Join(user, "hicolor/48x48/apps/both.png"),
		"sys":    filepath.Join(sys, "hicolor/48x48/apps/sys.png"), // themed beats loose
		"user":   filepath.Join(user, "hicolor/scalable/apps/user.svg"),
		"small":  filepath.Join(sys, "hicolor/16x16/apps/small.png"),
		"loose":  filepath.Join(pix, "loose.xpm"),
		"loose2": filepath.Join(pix, "loose2.png"),
	} {
		got, err := th.Find(name, 48, 1)
		if err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestIconthemeSearchPathEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		// XDG_DATA_DIRS is a colon-separated list, which cannot hold a
		// drive letter, and "/a" is not absolute on Windows.
		t.Skip("XDG_DATA_DIRS holds Unix absolute paths only")
	}
	env := map[string]string{"HOME": "/home/u", "XDG_DATA_DIRS": "/a:rel::/b"}
	got := searchPath(func(k string) string { return env[k] })
	want := []string{"/home/u/.local/share/icons", "/home/u/.icons", "/a/icons", "/b/icons", "/usr/share/pixmaps"}
	for i := range want {
		want[i] = filepath.FromSlash(want[i])
	}
	want[4] = "/usr/share/pixmaps"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	env = map[string]string{"XDG_DATA_HOME": "/d"}
	got = searchPath(func(k string) string { return env[k] })
	want = []string{filepath.FromSlash("/d/icons"), filepath.FromSlash("/usr/local/share/icons"), filepath.FromSlash("/usr/share/icons"), "/usr/share/pixmaps"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no HOME: got %q, want %q", got, want)
	}
}

func TestIconthemeLoad(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme":          iconthemeHicolor,
		"hicolor/scalable/apps/x.svg":  "<svg/>",
		"hicolor/48x48/apps/large.png": "",
	})
	th := &Theme{Path: []string{root}}
	data, p, err := th.Load("x", 32, 1)
	if err != nil || string(data) != "<svg/>" || filepath.Ext(p) != ".svg" {
		t.Fatalf("Load = %q, %q, %v", data, p, err)
	}
	if err := os.Truncate(filepath.Join(root, "hicolor/48x48/apps/large.png"), DefaultMaxFileSize+1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := th.Load("large", 48, 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("large: %v", err)
	}
	small := &Theme{Path: []string{root}, MaxFileSize: 5}
	if _, _, err := small.Load("x", 32, 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over MaxFileSize: %v", err)
	}
	all := &Theme{Path: []string{root}, MaxFileSize: math.MaxInt64}
	if data, _, err := all.Load("x", 32, 1); err != nil || string(data) != "<svg/>" {
		t.Errorf("huge MaxFileSize: %q, %v", data, err)
	}
	if _, _, err := th.Load("none", 48, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("none: %v", err)
	}
	for _, c := range [][2]int{{0, 1}, {16, 0}, {maxDim + 1, 1}, {16, maxScale + 1}} {
		if _, err := th.Find("x", c[0], c[1]); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("size %d scale %d: %v", c[0], c[1], err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "a\x00"} {
		if _, err := th.Find(n, 16, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("name %q: %v", n, err)
		}
	}
}

func TestIconthemeCache(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme":        iconthemeHicolor,
		"hicolor/48x48/apps/old.png": "",
	})
	th := &Theme{Path: []string{root}}
	if _, err := th.Find("new", 48, 1); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	iconthemeFiles(t, root, map[string]string{"hicolor/48x48/apps/new.png": ""})
	dir := filepath.Join(root, "hicolor/48x48/apps")
	old := time.Now().Add(-time.Hour)
	// Make sure the directory's time differs from the one cached.
	th.mu.Lock()
	l := th.c.dirs[dir]
	l.mod = old
	th.c.dirs[dir] = l
	th.mu.Unlock()
	// Within checkInterval the cache is trusted.
	if _, err := th.Find("new", 48, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before interval: %v", err)
	}
	th.mu.Lock()
	th.c.checked = time.Now().Add(-2 * checkInterval)
	th.mu.Unlock()
	if _, err := th.Find("new", 48, 1); err != nil {
		t.Fatalf("after interval: %v", err)
	}
	// Refresh forgets at once.
	iconthemeFiles(t, root, map[string]string{"hicolor/48x48/apps/newer.png": ""})
	th.mu.Lock()
	l = th.c.dirs[dir]
	l.mod = old
	th.c.dirs[dir] = l
	th.mu.Unlock()
	th.Refresh()
	if _, err := th.Find("newer", 48, 1); err != nil {
		t.Fatalf("after Refresh: %v", err)
	}
	// A changed index.theme makes the cache stale.
	th.mu.Lock()
	index := filepath.Join(root, "hicolor", "index.theme")
	was := th.c.probed[index]
	was.mod = old
	th.c.probed[index] = was
	stale := th.c.stale()
	th.mu.Unlock()
	if !stale {
		t.Error("changed index.theme not seen")
	}
}

// expire makes the next lookup check the disk.
func expire(th *Theme) {
	th.mu.Lock()
	th.c.checked = time.Now().Add(-2 * checkInterval)
	th.mu.Unlock()
}

// A theme installed after first use is found, and so is an index.theme
// that appears in an earlier directory of the path.
func TestIconthemeInstalledLater(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	// hicolor has the icon, so no lookup lists the path's directories.
	iconthemeFiles(t, b, map[string]string{
		"hicolor/index.theme":      iconthemeHicolor,
		"hicolor/48x48/apps/x.png": "",
	})
	th := &Theme{Name: "new", Path: []string{a, b}}
	if got := iconthemeRel(t, th, b, "x", 48, 1); got != "hicolor/48x48/apps/x.png" {
		t.Fatal(got)
	}
	const index = "[Icon Theme]\nDirectories=apps\n[apps]\nSize=48\n"
	iconthemeFiles(t, b, map[string]string{"new/index.theme": index, "new/apps/x.png": ""})
	expire(th)
	if got := iconthemeRel(t, th, b, "x", 48, 1); got != "new/apps/x.png" {
		t.Errorf("installed theme: %s", got)
	}

	// The theme's folder is in a already, without an index.theme.
	iconthemeFiles(t, a, map[string]string{"new/other/x.png": ""})
	th.Refresh()
	if got := iconthemeRel(t, th, b, "x", 48, 1); got != "new/apps/x.png" {
		t.Fatal(got)
	}
	iconthemeFiles(t, a, map[string]string{"new/index.theme": strings.ReplaceAll(index, "apps", "other")})
	expire(th)
	if got := iconthemeRel(t, th, a, "x", 48, 1); got != "new/other/x.png" {
		t.Errorf("index.theme in an earlier directory: %s", got)
	}
}

// A folder or a dangling link named like an icon does not hide the icon.
func TestIconthemeNotAFile(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme":      iconthemeHicolor,
		"hicolor/48x48/apps/d.svg": "",
		"hicolor/48x48/apps/l.svg": "",
		"p.svg":                    "",
	})
	for _, d := range []string{"hicolor/48x48/apps/d.png", "p.png"} {
		if err := os.Mkdir(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"d": "hicolor/48x48/apps/d.svg", "p": "p.svg"}
	if err := os.Symlink(filepath.Join(root, "gone"), filepath.Join(root, "hicolor/48x48/apps/l.png")); err == nil {
		want["l"] = "hicolor/48x48/apps/l.svg" // Windows may not allow links
	}
	th := &Theme{Path: []string{root}}
	for name, path := range want {
		if got := iconthemeRel(t, th, root, name, 48, 1); got != path {
			t.Errorf("%s: %s, want %s", name, got, path)
		}
	}
}

func TestIconthemeHostileIndex(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme": `[Icon Theme]
Inherits=../evil,,hicolor
Directories=../../outside,/abs,a/../b,ok,big,neg,nosize,ok,scale
[../../outside]
Size=16
[/abs]
Size=16
[a/../b]
Size=16
[big]
Size=99999999999999999999
[neg]
Size=-4
[nosize]
Type=Fixed
[scale]
Size=16
Scale=1000
[ok]
Size=16
Type=Fixed
`,
		"hicolor/ok/x.png":     "",
		"hicolor/big/y.png":    "",
		"hicolor/neg/y.png":    "",
		"hicolor/nosize/y.png": "",
		"hicolor/scale/y.png":  "",
	})
	th := &Theme{Path: []string{root}}
	th.Find("x", 16, 1)
	ix := th.c.themes["hicolor"]
	var names []string
	for _, s := range ix.subdirs {
		names = append(names, s.name)
	}
	if !reflect.DeepEqual(names, []string{"ok"}) || !reflect.DeepEqual(ix.parents, []string{"hicolor"}) {
		t.Errorf("subdirs %q parents %q", names, ix.parents)
	}
	if _, err := th.Find("y", 16, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("y: %v", err)
	}
}

func TestIconthemeUserTheme(t *testing.T) {
	cfg := t.TempDir()
	if got := userTheme(nil, []string{cfg}, ""); got != "hicolor" {
		t.Errorf("nothing set: %q", got)
	}
	// Plasma and GNOME store no theme while theirs is the default one.
	for desktop, want := range map[string]string{"KDE": "breeze", "ubuntu:GNOME": "Adwaita", "XFCE": "hicolor"} {
		if got := userTheme(nil, []string{cfg}, desktop); got != want {
			t.Errorf("nothing set on %s: %q", desktop, got)
		}
	}
	sys := t.TempDir()
	iconthemeFiles(t, sys, map[string]string{"kdeglobals": "[Icons]\nTheme=oxygen\n"})
	if got := userTheme(nil, []string{cfg, sys}, "KDE"); got != "oxygen" {
		t.Errorf("system kdeglobals: %q", got)
	}
	iconthemeFiles(t, cfg, map[string]string{"kdeglobals": "[General]\nx=1\n[Icons]\nTheme=breeze-dark\n"})
	if got := userTheme(nil, []string{cfg}, ""); got != "breeze-dark" {
		t.Errorf("kdeglobals: %q", got)
	}
	iconthemeFiles(t, cfg, map[string]string{"gtk-3.0/settings.ini": "[Settings]\ngtk-icon-theme-name = Papirus\n"})
	if got := userTheme(nil, []string{cfg}, ""); got != "Papirus" {
		t.Errorf("gtk-3.0: %q", got)
	}
	iconthemeFiles(t, cfg, map[string]string{"gtk-4.0/settings.ini": "[Settings]\ngtk-icon-theme-name=../bad\n"})
	if got := userTheme(nil, []string{cfg}, ""); got != "Papirus" {
		t.Errorf("bad gtk-4.0 name: %q", got)
	}
	portal := map[string]any{"org.kde.kdeglobals.Icons/Theme": "breeze", "org.gnome.desktop.interface/icon-theme": uint32(3)}
	setting := func(ns, key string) (any, error) {
		if v, ok := portal[ns+"/"+key]; ok {
			return v, nil
		}
		return nil, errors.New("no such setting")
	}
	if got := userTheme(setting, []string{cfg}, ""); got != "breeze" {
		t.Errorf("portal kde: %q", got)
	}
	portal["org.gnome.desktop.interface/icon-theme"] = "Adwaita"
	if got := userTheme(setting, []string{cfg}, ""); got != "Adwaita" {
		t.Errorf("portal gnome: %q", got)
	}
	// On KDE, GNOME's key and the GTK files may be another session's.
	if got := userTheme(setting, []string{cfg}, "KDE"); got != "breeze" {
		t.Errorf("portal on KDE: %q", got)
	}
	if got := userTheme(nil, []string{cfg}, "KDE"); got != "breeze-dark" {
		t.Errorf("files on KDE: %q", got)
	}
	// The system's kdeglobals too comes before the user's GTK files.
	user := t.TempDir()
	iconthemeFiles(t, user, map[string]string{"gtk-3.0/settings.ini": "[Settings]\ngtk-icon-theme-name=Papirus\n"})
	if got := userTheme(nil, []string{user, sys}, "KDE"); got != "oxygen" {
		t.Errorf("system kdeglobals against GTK on KDE: %q", got)
	}
	// Only the GTK portal answering, on KDE: kdeglobals still wins.
	delete(portal, "org.kde.kdeglobals.Icons/Theme")
	if got := userTheme(setting, []string{cfg}, "KDE"); got != "breeze-dark" {
		t.Errorf("GNOME's key against kdeglobals on KDE: %q", got)
	}
	// GNOME's key still comes before the GTK files there.
	if got := userTheme(setting, []string{user}, "KDE"); got != "Adwaita" {
		t.Errorf("GNOME's key against GTK files on KDE: %q", got)
	}
}

func FuzzParseIndex(f *testing.F) {
	f.Add([]byte(iconthemeHicolor))
	f.Add([]byte("[Icon Theme]\nInherits=a,b;c\nDirectories=x,x,y\nScaledDirectories=y@2\n[x]\nSize=1\nType=Threshold\nThreshold=99\n[y@2]\nSize=4\nScale=2\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		df, err := desktopentry.ParseBytes(b)
		if err != nil {
			return
		}
		ix := parseIndex(df)
		if ix == nil {
			return
		}
		if len(ix.subdirs) > maxSubdirs {
			t.Fatal("too many subdirs")
		}
		for _, s := range ix.subdirs {
			if !validSubdir(s.name) || s.size < 1 || s.size > maxDim || s.scale < 1 || s.scale > maxScale {
				t.Fatalf("bad subdir %+v", s)
			}
			for _, size := range []int{1, 48, maxDim} {
				s.matches(size, 1)
				if s.distance(size, maxScale) < 0 {
					t.Fatalf("negative distance %+v", s)
				}
			}
		}
		for _, p := range ix.parents {
			if !validName(p) {
				t.Fatalf("bad parent %q", p)
			}
		}
	})
}
