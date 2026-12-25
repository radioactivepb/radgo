package sysfont

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: the
// settings are read through the session bus (#187).
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// useSettings makes the package see c, d and lang as the user's
// settings, and no installed fonts to rank families by, for the rest of
// the test.
func useSettings(t *testing.T, c *fontconfig.Config, d *fontconfig.Desktop, lang string) {
	t.Helper()
	oc, od, ol, oi := loadConfig, loadDesktop, localeLang, installedFonts
	loadConfig = func() *fontconfig.Config { return c }
	loadDesktop = func() *fontconfig.Desktop { return d }
	localeLang = func() string { return lang }
	installedFonts = func() *Index { return NewIndex(nil, nil) }
	cfgOnce, deskOnce = sync.Once{}, sync.Once{}
	t.Cleanup(func() {
		loadConfig, loadDesktop, localeLang, installedFonts = oc, od, ol, oi
		cfgOnce, deskOnce = sync.Once{}, sync.Once{}
	})
}

const testConf = `<fontconfig>
<dir>/opt/extra-fonts</dir>
<match><test name="family"><string>sans</string></test><edit name="family" mode="assign"><string>sans-serif</string></edit></match>
<match><test qual="all" name="family" compare="not_eq"><string>sans-serif</string></test>
  <test qual="all" name="family" compare="not_eq"><string>monospace</string></test>
  <edit name="family" mode="append_last"><string>sans-serif</string></edit></match>
<alias><family>sans-serif</family><prefer><family>Noto Sans</family><family>DejaVu Sans</family></prefer></alias>
<alias><family>monospace</family><prefer><family>Fira Mono</family></prefer></alias>
<alias><family>system-ui</family><prefer><family>Inter</family></prefer></alias>
<alias binding="same"><family>Helvetica</family><accept><family>Nimbus Sans</family></accept></alias>
<match><test name="lang" compare="contains"><string>ja</string></test><test name="family"><string>sans-serif</string></test>
  <edit name="family" mode="prepend"><string>Noto Sans CJK JP</string></edit></match>
<selectfont><rejectfont><glob>*/rejected-*</glob></rejectfont></selectfont>
</fontconfig>`

func testConfig(t *testing.T) *fontconfig.Config {
	c, err := fontconfig.Parse("/etc/fonts/fonts.conf", []byte(testConf))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPreferred(t *testing.T) {
	desk := &fontconfig.Desktop{UI: fontconfig.DesktopFont{Family: "Helvetica", Size: 11},
		Monospace: fontconfig.DesktopFont{Family: "Hack", Size: 10}}
	useSettings(t, testConfig(t), desk, "en-us")
	helvetica := NewIndex([]Font{{Info: sfnt.Info{Family: "Helvetica"}}}, nil)
	installedFonts = func() *Index { return helvetica }
	linuxSans := sansFor("linux")
	cases := []struct {
		family, lang string
		want         []string
	}{
		// Desktop UI font, its metric alias, then system-ui's chain.
		{"system-ui", "", append([]string{"Helvetica", "Nimbus Sans", "Inter", "Noto Sans", "DejaVu Sans"}, linuxSans...)},
		{"monospace", "", append([]string{"Hack", "Fira Mono"}, monoFor("linux")...)},
		{"sans-serif", "ja", append([]string{"Noto Sans", "DejaVu Sans", "Noto Sans CJK JP"}, linuxSans...)},
		{"sans", "", append([]string{"Noto Sans", "DejaVu Sans"}, linuxSans...)},
		{"Some Font", "", []string{"Some Font", "Noto Sans", "DejaVu Sans"}},
	}
	for _, tc := range cases {
		got := preferred("linux", tc.family, tc.lang)
		want := dedupe(tc.want)
		if !slices.Equal(got, want) {
			t.Errorf("preferred(%q, %q)\n got %q\nwant %q", tc.family, tc.lang, got, want)
		}
	}
	// The locale's language is used when none is given.
	useSettings(t, testConfig(t), &fontconfig.Desktop{}, "ja-jp")
	if got := preferred("linux", "sans-serif", ""); !slices.Contains(got, "Noto Sans CJK JP") {
		t.Errorf("locale lang not used: %q", got)
	}
	// macOS and Windows: built-in lists, settings not read.
	if got := preferred("darwin", "system-ui", ""); !slices.Equal(got, sansFor("darwin")) {
		t.Errorf("darwin: %q", got)
	}
	// Cascadia Mono is in Windows's list only from a font directory (#525).
	for _, c := range []struct {
		fonts []Font
		want  []string
	}{
		{nil, []string{"Consolas", "Courier New"}},
		{[]Font{{Info: sfnt.Info{Family: "Cascadia Mono"}, registered: true}}, []string{"Consolas", "Courier New"}},
		{[]Font{{Info: sfnt.Info{Family: "Cascadia Mono"}}}, monoFor("windows")},
	} {
		x := NewIndex(c.fonts, nil)
		installedFonts = func() *Index { return x }
		if got := preferred("windows", "monospace", ""); !slices.Equal(got, c.want) {
			t.Errorf("windows with %v: %q, want %q", c.fonts, got, c.want)
		}
		if got := preferred("windows", "Cascadia Mono", ""); !slices.Equal(got, []string{"Cascadia Mono"}) {
			t.Errorf("windows by name: %q", got)
		}
	}
	if got := preferred("windows", "Arial", ""); !slices.Equal(got, []string{"Arial"}) {
		t.Errorf("windows Arial: %q", got)
	}
}

func dedupe(in []string) []string {
	var out []string
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func TestPreferredNoSettings(t *testing.T) {
	// No fontconfig files and no desktop: the built-in lists, unchanged
	// from before sysfont read settings.
	useSettings(t, &fontconfig.Config{}, &fontconfig.Desktop{}, "")
	if got := preferred("linux", "system-ui", ""); !slices.Equal(got, sansFor("linux")) {
		t.Errorf("system-ui: %q", got)
	}
	if got := preferred("linux", "monospace", ""); !slices.Equal(got, monoFor("linux")) {
		t.Errorf("monospace: %q", got)
	}
	for _, g := range []string{"serif", "emoji", "math"} {
		if got := preferred("linux", g, ""); g != "math" && len(got) == 0 {
			t.Errorf("%s: empty", g)
		}
	}
}

func TestDirsAndRejectFromConfig(t *testing.T) {
	if !usesFontconfig(runtime.GOOS) {
		t.Skip("fontconfig is not used on " + runtime.GOOS)
	}
	useSettings(t, testConfig(t), &fontconfig.Desktop{}, "")
	if d := Dirs(); !slices.Contains(d, "/opt/extra-fonts") {
		t.Errorf("Dirs = %q", d)
	}
	// Scan() with no arguments drops rejected files; Scan(dir) does not.
	dir := t.TempDir()
	b, err := os.ReadFile("../sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"kept.ttf", "rejected-x.ttf"} {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_DATA_DIRS", "/nonexistent")
	// XDG_DATA_HOME/fonts is the first default directory.
	if err := os.Mkdir(filepath.Join(dir, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"kept.ttf", "rejected-x.ttf"} {
		os.Rename(filepath.Join(dir, n), filepath.Join(dir, "fonts", n))
	}
	var names []string
	for _, f := range Scan() {
		if filepath.Dir(f.Path) == filepath.Join(dir, "fonts") {
			names = append(names, filepath.Base(f.Path))
		}
	}
	if !slices.Equal(names, []string{"kept.ttf"}) {
		t.Errorf("Scan() found %q", names)
	}
	if n := len(Scan(filepath.Join(dir, "fonts"))); n != 2 {
		t.Errorf("Scan(dir) found %d fonts, want 2", n)
	}
}

// TestSystemSettings logs what this machine's settings give; with
// fc-match installed it checks that the first installed family in
// Preferred order is fc-match's choice for a Latin-script language.
func TestSystemSettings(t *testing.T) {
	if !usesFontconfig(runtime.GOOS) {
		t.Skip("fontconfig is not used on " + runtime.GOOS)
	}
	fonts := Scan()
	fcMatch, _ := exec.LookPath("fc-match")
	for _, g := range []string{"sans-serif", "serif", "monospace"} {
		p := Preferred(g, "en")
		t.Logf("%s: %d families, first %q", g, len(p), p[:min(3, len(p))])
		f, ok := Match(fonts, p, 400, false)
		if !ok || fcMatch == "" {
			continue
		}
		cmd := exec.Command(fcMatch, "--format", "%{family[0]}", strings.ReplaceAll(g, "-", `\-`)+":lang=en")
		cmd.Env = append(os.Environ(), "FC_LANG=en")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(f.Family, string(out)) {
			t.Errorf("%s: Match(Preferred) = %q, fc-match = %q", g, f.Family, out)
		}
	}
}

// A configuration naming 1024 long families that differ only at the end
// made the case-insensitive dedupe in preferred quadratic (0.3 review 2).
func TestPreferredManyLongFamilies(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<fontconfig><match><edit name="family" mode="append_last">`)
	for i := range 1024 {
		fmt.Fprintf(&b, "<string>%s%04d</string>", strings.Repeat("a", 1000), i)
	}
	b.WriteString(`</edit></match></fontconfig>`)
	c, err := fontconfig.Parse("/etc/fonts/fonts.conf", []byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	useSettings(t, c, &fontconfig.Desktop{UI: fontconfig.DesktopFont{Family: "Inter"}}, "en")
	start := time.Now()
	got := preferred("linux", "system-ui", "")
	d := time.Since(start)
	t.Logf("preferred: %v", d)
	if d > testutil.Scale(time.Second) {
		t.Errorf("preferred took %v", d)
	}
	if len(got) < 1024 {
		t.Errorf("%d families", len(got))
	}
}
