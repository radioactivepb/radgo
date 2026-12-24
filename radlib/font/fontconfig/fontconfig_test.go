package fontconfig

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: ReadDesktop
// talks to the session bus (#187).
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

const head = `<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">
<fontconfig>
`

func conf(body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(head + body + "\n</fontconfig>\n")}
}

// root makes the tests' absolute Unix paths absolute on the host: on
// Windows "/etc" has no drive letter and is relative, so there it becomes
// "C:/etc" (the FS gets the same names, as fsPath drops the volume).
var root = map[bool]string{true: "C:"}[runtime.GOOS == "windows"]

// rooted puts root before every element text that starts with "/".
func rooted(s string) string { return strings.ReplaceAll(s, ">/", ">"+root+"/") }

// rconf is conf with rooted paths.
func rconf(body string) *fstest.MapFile { return conf(rooted(body)) }

// abs is p (a Unix absolute path) as Load reports it on this host.
func abs(p ...string) []string {
	out := make([]string, len(p))
	for i, x := range p {
		out[i] = filepath.FromSlash(root + x)
	}
	return out
}

// topConf is the Options.File that names /etc/fonts/fonts.conf on a system
// without that default (macOS, Windows), "" (the default) elsewhere.
func topConf() string {
	if systemConfigDirs(runtime.GOOS) != nil {
		return ""
	}
	return root + "/etc/fonts/fonts.conf"
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func mustParse(t *testing.T, body string) *Config {
	t.Helper()
	c, err := Parse("test.conf", []byte(head+body+"</fontconfig>"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sub(c *Config, lang string, fams ...string) string {
	return strings.Join(c.Substitute(Pattern{Families: fams, Lang: lang}), ",")
}

func TestLoadIncludes(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/fonts/fonts.conf": rconf(`<dir>/usr/share/fonts</dir>
			<dir prefix="xdg">fonts</dir>
			<dir>~/.fonts</dir>
			<dir prefix="relative">local-fonts</dir>
			<dir>relative/no/prefix</dir>
			<include ignore_missing="yes">conf.d</include>
			<include ignore_missing="yes">missing.conf</include>
			<include>also-missing.conf</include>
			<alias><family>sans-serif</family><prefer><family>Last</family></prefer></alias>`),
		"etc/fonts/conf.d/10-a.conf":      conf(`<alias><family>sans-serif</family><prefer><family>A</family></prefer></alias>`),
		"etc/fonts/conf.d/50-user.conf":   conf(`<include ignore_missing="yes" prefix="xdg">fontconfig/fonts.conf</include><include ignore_missing="yes">local.conf</include>`),
		"etc/fonts/conf.d/9-b.conf":       conf(`<alias><family>sans-serif</family><prefer><family>B</family></prefer></alias>`),
		"etc/fonts/conf.d/README":         {Data: []byte("not a conf")},
		"etc/fonts/conf.d/x-skipped.conf": rconf(`<alias><family>sans-serif</family><prefer><family>X</family></prefer></alias>`),
		"etc/fonts/conf.d/60-bad.conf":    {Data: []byte("<fontconfig><alias>")},
		"etc/fonts/conf.d/61-self.conf":   conf(`<include>/etc/fonts/conf.d/61-self.conf</include>`),
		"etc/fonts/local.conf":            conf(`<alias><family>sans-serif</family><prefer><family>Local</family></prefer></alias>`),
		"home/u/.config/fontconfig/fonts.conf": rconf(`<alias><family>sans-serif</family><prefer><family>User</family></prefer></alias>
			<selectfont><rejectfont><glob>/usr/share/fonts/bad/*</glob></rejectfont></selectfont>`),
	}
	c, err := Load(&Options{FS: fsys, File: topConf(), Getenv: env(map[string]string{"HOME": root + "/home/u"})})
	if err != nil {
		t.Fatal(err)
	}
	// Each prefer goes just before sans-serif, so families keep file order.
	if got := sub(c, "", "sans-serif"); got != "A,User,Local,B,Last,sans-serif" {
		t.Errorf("Substitute = %s", got)
	}
	wantFiles := abs("/etc/fonts/fonts.conf", "/etc/fonts/conf.d/10-a.conf", "/etc/fonts/conf.d/50-user.conf",
		"/home/u/.config/fontconfig/fonts.conf", "/etc/fonts/local.conf", "/etc/fonts/conf.d/60-bad.conf",
		"/etc/fonts/conf.d/61-self.conf", "/etc/fonts/conf.d/9-b.conf")
	if got := c.Files(); !slices.Equal(got, wantFiles) {
		t.Errorf("Files = %q", got)
	}
	wantDirs := abs("/usr/share/fonts", "/home/u/.local/share/fonts", "/home/u/.fonts", "/etc/fonts/local-fonts")
	if got := c.Dirs(); !slices.Equal(got, wantDirs) {
		t.Errorf("Dirs = %q", got)
	}
	sk := strings.Join(c.Skipped(), "\n")
	for _, want := range []string{"relative/no/prefix", "also-missing.conf is missing", "60-bad.conf"} {
		if !strings.Contains(sk, want) {
			t.Errorf("Skipped lacks %q:\n%s", want, sk)
		}
	}
	if strings.Contains(sk, "missing.conf is missing") && !strings.Contains(sk, "also-missing") {
		t.Errorf("ignore_missing include listed:\n%s", sk)
	}
	if !c.Rejected(root+"/usr/share/fonts/bad/x.ttf") || c.Rejected(root+"/usr/share/fonts/good/x.ttf") {
		t.Error("Rejected")
	}
}

func TestLoadXDGConfigHome(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/fonts/fonts.conf":          conf(`<include ignore_missing="yes" prefix="xdg">fontconfig/conf.d</include><dir prefix="xdg">f</dir>`),
		"x/fontconfig/conf.d/01-u.conf": rconf(`<alias><family>monospace</family><prefer><family>Mine Mono</family></prefer></alias>`),
	}
	c, err := Load(&Options{FS: fsys, File: topConf(), Getenv: env(map[string]string{"HOME": root + "/home/u", "XDG_CONFIG_HOME": root + "/x", "XDG_DATA_HOME": root + "/d"})})
	if err != nil {
		t.Fatal(err)
	}
	if got := sub(c, "", "monospace"); got != "Mine Mono,monospace" {
		t.Errorf("Substitute = %s", got)
	}
	if got := c.Dirs(); !slices.Equal(got, abs("/d/f")) {
		t.Errorf("Dirs = %q", got)
	}
	// No HOME and no XDG variables: xdg paths are dropped, not guessed.
	c, err = Load(&Options{FS: fsys, File: topConf(), Getenv: env(nil)})
	if err != nil || len(c.Dirs()) != 0 || len(c.Files()) != 1 {
		t.Errorf("no HOME: %v %q %q", err, c.Dirs(), c.Files())
	}
}

func TestLoadEnvFile(t *testing.T) {
	fsys := fstest.MapFS{
		"cfg/fonts.conf":  conf(`<include>extra.conf</include>`),
		"cfg/extra.conf":  rconf(`<dir>/e</dir>`),
		"other/main.conf": rconf(`<dir>/o</dir>`),
	}
	c, err := Load(&Options{FS: fsys, Getenv: env(map[string]string{"FONTCONFIG_PATH": root + "/cfg"})})
	if err != nil || !slices.Equal(c.Dirs(), abs("/e")) {
		t.Errorf("FONTCONFIG_PATH: %v %q", err, c.Dirs())
	}
	c, err = Load(&Options{FS: fsys, Getenv: env(map[string]string{"FONTCONFIG_FILE": root + "/other/main.conf"})})
	if err != nil || !slices.Equal(c.Dirs(), abs("/o")) {
		t.Errorf("FONTCONFIG_FILE: %v %q", err, c.Dirs())
	}
	_, err = Load(&Options{FS: fsys, File: root + "/nope.conf"})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing explicit file: %v", err)
	}
	c, err = Load(&Options{FS: fstest.MapFS{}, Getenv: env(nil)})
	if err != nil || c == nil || len(c.Files()) != 0 {
		t.Errorf("no system config: %v", err)
	}
}

// fontconfig looks a relative include up in $FONTCONFIG_PATH and then in
// its built-in directory, so a top-level file elsewhere that includes the
// system's gets the system's conf.d (#153).
func TestLoadIncludeSystemDir(t *testing.T) {
	if systemConfigDirs(runtime.GOOS) == nil {
		t.Skip("no built-in configuration directory")
	}
	// The first system directory is /etc/fonts only on some systems.
	sys := strings.TrimPrefix(systemConfigDirs(runtime.GOOS)[0], "/")
	fsys := fstest.MapFS{
		"tmp/x/fonts.conf": conf(`<include>/` + sys + `/fonts.conf</include>
			<include>both.conf</include><include>path.conf</include><include>beside.conf</include>`),
		"tmp/x/both.conf":         conf(`<dir>/top</dir>`),
		"tmp/x/beside.conf":       conf(`<dir>/beside</dir>`),
		sys + "/fonts.conf":       conf(`<include ignore_missing="yes">conf.d</include>`),
		sys + "/conf.d/10-a.conf": conf(`<dir>/confd</dir>`),
		sys + "/both.conf":        conf(`<dir>/system</dir>`),
		sys + "/path.conf":        conf(`<dir>/system-not-path</dir>`),
		"cfg/path.conf":           conf(`<dir>/path</dir>`),
	}
	c, err := Load(&Options{FS: fsys, File: "/tmp/x/fonts.conf", Getenv: env(map[string]string{"FONTCONFIG_PATH": "/cfg"})})
	if err != nil {
		t.Fatal(err)
	}
	// The top-level file's directory comes last: only beside.conf is
	// found there.
	if got, want := c.Dirs(), []string{"/confd", "/system", "/path", "/beside"}; !slices.Equal(got, want) {
		t.Errorf("Dirs = %q, want %q (Skipped: %q)", got, want, c.Skipped())
	}
}

func TestLoadErrors(t *testing.T) {
	fsys := fstest.MapFS{
		"bad.conf":   {Data: []byte("<fontconfig><dir>")},
		"root.conf":  {Data: []byte("<notfontconfig/>")},
		"empty.conf": {Data: nil},
		"dir.conf":   {Mode: fs.ModeDir},
	}
	for _, f := range []string{"/bad.conf", "/root.conf", "/empty.conf"} {
		if _, err := Load(&Options{FS: fsys, File: f}); !errors.Is(err, ErrSyntax) {
			t.Errorf("%s: %v", f, err)
		}
	}
	if _, err := Load(&Options{FS: fsys, File: "/dir.conf"}); err == nil {
		t.Error("directory as top file: no error")
	}
	deep := strings.Repeat("<a>", maxNesting+1) + strings.Repeat("</a>", maxNesting+1)
	if _, err := Parse("deep", []byte("<fontconfig>"+deep+"</fontconfig>")); !errors.Is(err, ErrTooLarge) {
		t.Errorf("deep nesting: %v", err)
	}
	if _, err := Parse("big", make([]byte, DefaultMaxBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big Parse: %v", err)
	}
}

func TestLoadLimits(t *testing.T) {
	// A chain of includes deeper than MaxDepth.
	fsys := fstest.MapFS{}
	for i := range 10 {
		name := "c/" + string(rune('a'+i)) + ".conf"
		next := "/c/" + string(rune('a'+i+1)) + ".conf"
		fsys[name] = rconf(`<dir>/` + string(rune('a'+i)) + `</dir><include ignore_missing="yes">` + next + `</include>`)
	}
	c, err := Load(&Options{FS: fsys, File: root + "/c/a.conf", MaxDepth: 3})
	if !errors.Is(err, ErrTooLarge) || len(c.Dirs()) != 4 {
		t.Errorf("depth: %v %q", err, c.Dirs())
	}
	c, err = Load(&Options{FS: fsys, File: root + "/c/a.conf", MaxFiles: 2})
	if !errors.Is(err, ErrTooLarge) || len(c.Files()) != 2 {
		t.Errorf("files: %v %q", err, c.Files())
	}
	c, err = Load(&Options{FS: fsys, File: root + "/c/a.conf", MaxBytes: int64(len(fsys["c/a.conf"].Data)) + 10})
	if !errors.Is(err, ErrTooLarge) || len(c.Files()) != 1 {
		t.Errorf("bytes: %v %q", err, c.Files())
	}
	if _, err := Load(&Options{FS: fsys, File: root + "/c/a.conf"}); err != nil {
		t.Errorf("default limits: %v", err)
	}
	// A directory with too many entries.
	big := fstest.MapFS{"top.conf": rconf(`<include>/d</include>`)}
	for i := range maxDirEntries + 1 {
		big["d/"+strconv.Itoa(i)+".conf"] = &fstest.MapFile{Data: []byte(head + "</fontconfig>")}
	}
	if _, err := Load(&Options{FS: big, File: root + "/top.conf"}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big dir: %v", err)
	}
}

func TestResetDirs(t *testing.T) {
	c := mustParse(t, rooted(`<dir>/a</dir><dir>/b</dir><dir>/a</dir><reset-dirs/><dir>/c</dir>`))
	if got := c.Dirs(); !slices.Equal(got, abs("/c")) {
		t.Errorf("Dirs = %q", got)
	}
}

func TestEditModes(t *testing.T) {
	// Each mode with a matching family test (at "B") and without one
	// (test on lang), over the family list A,B,C.
	cases := []struct{ mode, matched, unmatched string }{
		{"assign", "A,X,Y,C", "X,Y"},
		{"assign_replace", "X,Y", "X,Y"},
		{"prepend", "A,X,Y,B,C", "X,Y,A,B,C"},
		{"prepend_first", "X,Y,A,B,C", "X,Y,A,B,C"},
		{"append", "A,B,X,Y,C", "A,B,C,X,Y"},
		{"append_last", "A,B,C,X,Y", "A,B,C,X,Y"},
		{"delete", "A,C", ""},
		{"delete_all", "", ""},
	}
	for _, tc := range cases {
		edit := `<edit name="family" mode="` + tc.mode + `"><string>X</string><string>Y</string></edit>`
		c := mustParse(t, `<match><test name="family"><string>b</string></test>`+edit+`</match>`)
		if got := sub(c, "", "A", "B", "C"); got != tc.matched {
			t.Errorf("%s with match = %q, want %q", tc.mode, got, tc.matched)
		}
		c = mustParse(t, `<match><test name="lang" compare="contains"><string>ja</string></test>`+edit+`</match>`)
		if got := sub(c, "ja-JP", "A", "B", "C"); got != tc.unmatched {
			t.Errorf("%s without match = %q, want %q", tc.mode, got, tc.unmatched)
		}
		if got := sub(c, "ko", "A", "B", "C"); got != "A,B,C" {
			t.Errorf("%s: rule applied for another lang: %q", tc.mode, got)
		}
	}
}

func TestAlias(t *testing.T) {
	c := mustParse(t, `
		<alias binding="same"><family>Helvetica</family><family>Arial</family>
			<prefer><family>Pre1</family><family>Pre2</family></prefer>
			<accept><family>Acc</family></accept>
			<default><family>sans-serif</family></default></alias>
		<alias><family>sans-serif</family><prefer><family>Noto Sans</family></prefer></alias>
		<alias><family>Unused</family></alias>`)
	if got := sub(c, "", "helvetica", "Times"); got != "Pre1,Pre2,helvetica,Acc,Times,Noto Sans,sans-serif" {
		t.Errorf("Substitute = %s", got)
	}
	// Arial gets the same edits; duplicates are removed, first kept.
	if got := sub(c, "", "Arial", "Helvetica"); got != "Pre1,Pre2,Arial,Acc,Helvetica,Noto Sans,sans-serif" {
		t.Errorf("Substitute = %s", got)
	}
}

func TestTests(t *testing.T) {
	rule := func(test string) *Config {
		return mustParse(t, `<match>`+test+`<edit name="family" mode="append_last"><string>Hit</string></edit></match>`)
	}
	cases := []struct {
		test string
		p    Pattern
		hit  bool
	}{
		{`<test name="family"><string>B</string></test>`, Pattern{Families: []string{"a", "b"}}, true},
		{`<test name="family" qual="first"><string>B</string></test>`, Pattern{Families: []string{"a", "b"}}, false},
		{`<test name="family" qual="not_first"><string>A</string></test>`, Pattern{Families: []string{"a", "b"}}, false},
		{`<test name="family" qual="all" compare="not_eq"><string>sans-serif</string></test>`, Pattern{Families: []string{"a", "b"}}, true},
		{`<test name="family" qual="all" compare="not_eq"><string>sans-serif</string></test>`, Pattern{Families: []string{"a", "Sans-Serif"}}, false},
		{`<test name="family" qual="all"><string>x</string></test>`, Pattern{}, true}, // absent passes all
		{`<test name="family"><string>x</string></test>`, Pattern{}, false},
		{`<test name="family" compare="not_eq"><string>x</string></test>`, Pattern{}, false},
		{`<test name="family" ignore-blanks="true"><string>DejaVuSans</string></test>`, Pattern{Families: []string{"Deja Vu Sans"}}, true},
		{`<test name="family"><string>DejaVuSans</string></test>`, Pattern{Families: []string{"Deja Vu Sans"}}, false},
		{`<test name="family" compare="contains"><string>mono</string></test>`, Pattern{Families: []string{"DejaVu Sans Mono"}}, true},
		{`<test name="family" compare="not_contains"><string>mono</string></test>`, Pattern{Families: []string{"DejaVu Sans Mono"}}, false},
		{`<test name="lang" compare="contains"><string>zh</string></test>`, Pattern{Lang: "zh_TW.UTF-8"}, true},
		{`<test name="lang"><string>zh-tw</string></test>`, Pattern{Lang: "zh_TW"}, true},
		{`<test name="lang"><string>zh-tw</string></test>`, Pattern{Lang: "C"}, false},
		{`<test name="weight" compare="more_eq"><const>bold</const></test>`, Pattern{Weight: 700}, true},
		{`<test name="weight" compare="more_eq"><const>bold</const></test>`, Pattern{Weight: 600}, false},
		{`<test name="weight" compare="less"><int>100</int></test>`, Pattern{Weight: 400}, true},
		{`<test name="weight" compare="eq"><const>medium</const></test>`, Pattern{Weight: 500}, true},
		{`<test name="weight" compare="more"><const>medium</const></test>`, Pattern{}, false},
		{`<test name="slant"><const>italic</const></test>`, Pattern{Slant: SlantItalic}, true},
		{`<test name="slant" compare="not_eq"><const>roman</const></test>`, Pattern{Slant: SlantOblique}, true},
		{`<test name="slant"><const>roman</const></test>`, Pattern{}, false},
	}
	for _, tc := range cases {
		c := rule(tc.test)
		got := slices.Contains(c.Substitute(tc.p), "Hit")
		if got != tc.hit {
			t.Errorf("%s on %+v: hit = %v", tc.test, tc.p, got)
		}
	}
}

// notFirstConf prepends X to B where B is in the list, but not first
// (#154).
const notFirstConf = `<fontconfig><match>
<test name="family" qual="not_first"><string>B</string></test>
<edit name="family" mode="prepend"><string>X</string></edit></match></fontconfig>`

// As in fontconfig, qual="not_first" looks at the first matching value and
// fails if that is the first of all, whatever matches after it.
func TestQualNotFirst(t *testing.T) {
	c, err := Parse("test.conf", []byte(notFirstConf))
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"B":       "B",
		"B,A":     "B,A",
		"B,A,B":   "B,A", // Substitute drops the second B
		"b,A,B":   "b,A",
		"A,B":     "A,X,B",
		"A,B,C":   "A,X,B,C",
		"A,B,C,B": "A,X,B,C",
		"A":       "A",
	} {
		if got := sub(c, "", strings.Split(in, ",")...); got != want {
			t.Errorf("%s: Substitute = %s, want %s", in, got, want)
		}
	}
}

// editPlaceCases are rules whose edits' place in the list depends on
// which value their tests marked (#182): want is what fontconfig 2.15
// makes of the families in.
var editPlaceCases = []struct{ rule, in, want string }{
	// The first test on a property marks, whatever later ones match.
	{placeTest("any", "eq", "C") + placeTest("not_first", "eq", "B") + placeEdit("assign", "X"), "C,B", "X,B"},
	{placeTest("any", "eq", "B") + placeTest("any", "eq", "C") + placeEdit("assign", "X"), "A,B,C", "A,X,C"},
	{placeTest("any", "eq", "C") + placeTest("first", "eq", "A") + placeEdit("delete", ""), "A,B,C", "A,B"},
	{placeTest("all", "not_eq", "Z") + placeTest("any", "eq", "B") + placeEdit("prepend", "X"), "A,B,C", "X,A,B,C"},
	{placeTest("any", "eq", "B") + placeTest("all", "not_eq", "Z") + placeEdit("append", "X"), "A,B,C", "A,B,X,C"},
	// assign moves the mark to the first of the new values.
	{placeTest("any", "eq", "B") + placeEdit("assign", "X") + placeEdit("assign", "Y"), "A,B,C", "A,Y,C"},
	{placeTest("any", "eq", "B") + placeEdit("assign", "X") + placeEdit("prepend", "Y"), "A,B,C", "A,Y,X,C"},
	{placeTest("any", "eq", "B") + placeEdit("assign", "X", "Y") + placeEdit("append", "Z"), "A,B,C", "A,X,Z,Y,C"},
	{placeTest("any", "eq", "B") + placeEdit("assign", "X", "Y") + placeEdit("delete", ""), "A,B,C", "A,Y,C"},
	{placeTest("any", "eq", "B") + placeEdit("assign", "") + placeEdit("append", "Y"), "A,B,C", "A,C,Y"},
	// A test of another target than the rule's marks nothing.
	{`<test name="family" target="scan"><string>B</string></test>` + placeEdit("prepend", "X"), "A,B,C", "X,A,B,C"},
	{`<test name="family" target="scan"><string>B</string></test>` + placeTest("any", "eq", "C") + placeEdit("prepend", "X"), "A,B,C", "A,B,X,C"},
}

// orderCases are rules that depend on tests and edits running in document
// order and on the <test>s of an <alias> (#396): want is what fontconfig
// 2.15 makes of the families in.
var orderCases = []struct{ rules, in, want string }{
	// A test sees the edits before it; when it fails, they stay.
	{match(eqB + placeEdit("assign_replace", "X") + eqB + placeEdit("append", "Y")), "B", "X"},
	{match(placeEdit("prepend", "X") + placeTest("any", "eq", "Z") + placeEdit("prepend", "Y")), "A,B", "X,A,B"},
	// An edit before a test has no mark yet.
	{match(placeEdit("prepend", "X") + eqB + placeEdit("prepend", "Y")), "A,B", "X,A,Y,B"},
	// The first test's mark stays, unless an edit dropped it.
	{match(eqB + placeEdit("prepend", "X") + placeTest("any", "eq", "C") + placeEdit("append", "Y")), "A,B,C", "A,X,B,Y,C"},
	{match(eqB + placeEdit("assign_replace", "X", "Q") + placeTest("any", "eq", "Q") + placeEdit("prepend", "Y")), "A,B", "X,Y,Q"},
	// A test that cannot be evaluated leaves what is before it.
	{match(placeEdit("prepend", "X") + `<test name="prgname"><string>nope</string></test>` + placeEdit("prepend", "Y")), "A,B", "X,A,B"},

	// An alias's tests come before its family test, and mark first.
	{aliasB(placeTest("any", "eq", "C")), "A,B", "A,B"},
	{aliasB(placeTest("any", "eq", "C")), "A,B,C", "A,B,X,C"},
	{aliasB(placeTest("any", "eq", "C")), "C,A,B", "X,C,A,B"},
	// Wherever they stand in it.
	{`<alias><family>B</family><prefer><family>X</family></prefer>` + placeTest("any", "eq", "Z") + `</alias>`, "A,B", "A,B"},
	// An alias's family test ignores blanks; a <match>'s does not.
	{`<alias><family>De Vu</family><prefer><family>X</family></prefer></alias>`, "A,devu", "A,X,devu"},
	{match(placeTest("any", "eq", "De Vu") + placeEdit("prepend", "X")), "A,devu", "A,devu"},
	// ignore-blanks counts for eq and not_eq, not for contains.
	{match(blanksTest("eq", "De Vu") + placeEdit("prepend", "X")), "A,devu", "A,X,devu"},
	{match(blanksTest("contains", "De Vu") + placeEdit("prepend", "X")), "A,devu", "A,devu"},
	{match(blanksTest("contains", "devu") + placeEdit("prepend", "X")), "A,De Vu Sans", "A,De Vu Sans"},
	{match(blanksTest("contains", "de vu") + placeEdit("prepend", "X")), "A,De Vu Sans", "A,X,De Vu Sans"},
}

func blanksTest(compare, family string) string {
	return `<test name="family" ignore-blanks="true" compare="` + compare + `"><string>` + family + `</string></test>`
}

const eqB = `<test name="family"><string>B</string></test>`

func match(body string) string { return "<match>" + body + "</match>" }

// aliasB is an alias for B preferring X, with tests in it.
func aliasB(tests string) string {
	return `<alias><family>B</family>` + tests + `<prefer><family>X</family></prefer></alias>`
}

func TestRuleOrder(t *testing.T) {
	for _, tc := range orderCases {
		c := mustParse(t, tc.rules)
		if got := sub(c, "", strings.Split(tc.in, ",")...); got != tc.want {
			t.Errorf("%s on %s: Substitute = %s, want %s", tc.rules, tc.in, got, tc.want)
		}
	}
}

// What a test that cannot be evaluated leaves out is listed.
func TestRuleOrderSkipped(t *testing.T) {
	const prgname = `<test name="prgname"><string>x</string></test>`
	for _, tc := range []struct {
		rules  string
		listed bool
	}{
		{match(prgname + placeEdit("prepend", "X")), true},
		{match(placeEdit("prepend", "X") + prgname + placeEdit("prepend", "Y")), true},
		{match(placeEdit("prepend", "X") + prgname), false}, // nothing is left out
		{match(placeEdit("prepend", "X") + prgname + `<edit name="size"><int>1</int></edit>`), false},
		{aliasB(prgname), true},
		{`<alias><family>B</family>` + prgname + `</alias>`, false}, // changes nothing
	} {
		c := mustParse(t, tc.rules)
		if got := len(c.Skipped()) == 1; got != tc.listed {
			t.Errorf("%s: Skipped = %q, listed want %v", tc.rules, c.Skipped(), tc.listed)
		}
	}
}

// fontTestCases are font rules with target="pattern" tests (#396): want is
// what fontconfig 2.15 makes of the face matched for in.
var fontTestCases = []struct {
	rules string
	in    Pattern
	want  Subpixel
}{
	// The family asked for, not the face's.
	{fontRule(patternTest("family", "Helvetica")), Pattern{Families: []string{"Helvetica"}}, SubpixelBGR},
	{fontRule(patternTest("family", "DejaVu Sans")), Pattern{Families: []string{"Helvetica"}}, SubpixelUnset},
	// As the pattern rules left it.
	{`<alias><family>Helvetica</family><prefer><family>Nimbus</family></prefer></alias>` +
		fontRule(patternTest("family", "Nimbus")), Pattern{Families: []string{"Helvetica"}}, SubpixelBGR},
	// Not as the font rules leave the face.
	{`<match><edit name="antialias"><bool>false</bool></edit></match>` +
		`<match target="font"><edit name="antialias"><bool>true</bool></edit></match>` +
		fontRule(`<test target="pattern" name="antialias"><bool>false</bool></test>`), Pattern{Families: []string{"Helvetica"}}, SubpixelBGR},
	{fontRule(`<test target="pattern" name="lang" compare="contains"><string>ja</string></test>`),
		Pattern{Families: []string{"Helvetica"}, Lang: "ja"}, SubpixelBGR},
}

func patternTest(name, family string) string {
	return `<test target="pattern" name="` + name + `"><string>` + family + `</string></test>`
}

func fontRule(tests string) string {
	return `<match target="font">` + tests + `<edit name="rgba"><const>bgr</const></edit></match>`
}

func TestFontRulePatternTests(t *testing.T) {
	for _, tc := range fontTestCases {
		c := mustParse(t, tc.rules)
		if got := c.Rendering(tc.in, "DejaVu Sans").Subpixel; got != tc.want {
			t.Errorf("%s on %+v: rgba = %v, want %v", tc.rules, tc.in, got, tc.want)
		}
	}
}

func placeTest(qual, compare, family string) string {
	return `<test name="family" qual="` + qual + `" compare="` + compare + `"><string>` + family + `</string></test>`
}

func placeEdit(mode string, families ...string) string {
	s := `<edit name="family" mode="` + mode + `">`
	for _, f := range families {
		if f != "" {
			s += `<string>` + f + `</string>`
		}
	}
	return s + `</edit>`
}

func TestEditPlace(t *testing.T) {
	for _, tc := range editPlaceCases {
		c := mustParse(t, "<match>"+tc.rule+"</match>")
		if got := sub(c, "", strings.Split(tc.in, ",")...); got != tc.want {
			t.Errorf("%s on %s: Substitute = %s, want %s", tc.rule, tc.in, got, tc.want)
		}
	}
}

// In a font rule, a target="pattern" test marks nothing: the prepended
// value goes to the start of the list, not before the value it matched.
func TestEditPlaceFontRule(t *testing.T) {
	c := mustParse(t, `
		<match><edit name="rgba"><int>1</int><int>2</int></edit></match>
		<match target="font"><test name="rgba" target="pattern"><int>2</int></test>
		<edit name="rgba" mode="prepend"><int>3</int></edit></match>`)
	if got := c.Rendering(Pattern{Families: []string{"A"}}, "").Subpixel; got != SubpixelVRGB {
		t.Errorf("Subpixel = %s, want vrgb", got)
	}
}

func TestSkippedRules(t *testing.T) {
	c := mustParse(t, `
		<match><test name="size" compare="less"><double>9</double></test><edit name="family"><string>Tiny</string></edit></match>
		<match><test name="prgname"><string>firefox</string></test><edit name="family"><string>FF</string></edit></match>
		<match><test name="family"><name>lang</name></test><edit name="family"><string>N</string></edit></match>
		<match><test name="family" compare="bogus"><string>x</string></test><edit name="family"><string>N</string></edit></match>
		<match><test name="family" target="font"><string>x</string></test><edit name="family"><string>N</string></edit></match>
		<match><test name="size"><double>9</double></test><edit name="spacing"><int>100</int></edit></match>
		<match target="scan"><edit name="family"><string>Scan</string></edit></match>
		<match><edit name="family" mode="prepend_first"><name>family</name></edit><edit name="family" mode="append_last"><string>Kept</string></edit></match>
		<selectfont><rejectfont><pattern><patelt name="family"><string>x</string></patelt></pattern></rejectfont></selectfont>
		<unknownelement/>`)
	if got := sub(c, "", "A"); got != "A,Kept" {
		t.Errorf("Substitute = %s", got)
	}
	sk := strings.Join(c.Skipped(), "\n")
	for _, want := range []string{"test on size", "test on prgname", "with <name>", "compare bogus", "target=\"font\"", "<pattern>", "<unknownelement>"} {
		if !strings.Contains(sk, want) {
			t.Errorf("Skipped lacks %q:\n%s", want, sk)
		}
	}
	// A rule whose only edits are unmodelled is dropped silently.
	if strings.Count(sk, "test on size") != 1 {
		t.Errorf("unmodelled-edit rule listed:\n%s", sk)
	}
}

func TestRendering(t *testing.T) {
	c := mustParse(t, `
		<match target="pattern"><edit name="rgba" mode="append"><const>rgb</const></edit></match>
		<match target="pattern"><edit name="hintstyle" mode="append"><const>hintslight</const></edit></match>
		<match target="pattern"><edit name="antialias" mode="append"><bool>true</bool></edit></match>
		<match target="pattern"><edit name="lcdfilter" mode="append"><const>lcddefault</const></edit></match>
		<match target="pattern"><test name="lang" compare="contains"><string>ja</string></test>
			<edit name="hintstyle" mode="prepend"><const>hintnone</const></edit></match>
		<match target="pattern"><edit name="dpi" mode="assign"><double>120</double></edit></match>
		<match target="font"><test name="family"><string>Bitmap Font</string></test>
			<edit name="antialias" mode="assign"><bool>false</bool></edit>
			<edit name="embeddedbitmap" mode="assign"><bool>true</bool></edit>
			<edit name="hinting" mode="assign"><bool>false</bool></edit></match>
		<match target="font"><test name="lang" compare="contains"><string>ja</string></test>
			<edit name="autohint" mode="assign"><bool>true</bool></edit></match>
		<match target="font"><test name="weight" compare="more_eq"><const>bold</const></test>
			<edit name="autohint" mode="assign"><bool>true</bool></edit></match>`)
	cases := []struct {
		p    Pattern
		font string
		want string
	}{
		{Pattern{Families: []string{"sans-serif"}}, "Noto Sans", "antialias=on hintstyle=slight rgba=rgb lcdfilter=default dpi=120"},
		{Pattern{Families: []string{"sans-serif"}, Lang: "ja"}, "Noto Sans", "antialias=on hintstyle=none rgba=rgb lcdfilter=default dpi=120"},
		{Pattern{Families: []string{"Bitmap Font"}}, "", "antialias=off hinting=off embeddedbitmap=on hintstyle=slight rgba=rgb lcdfilter=default dpi=120"},
		{Pattern{Families: []string{"sans-serif"}, Weight: 700}, "X", "antialias=on autohint=on hintstyle=slight rgba=rgb lcdfilter=default dpi=120"},
	}
	for _, tc := range cases {
		if got := c.Rendering(tc.p, tc.font).String(); got != tc.want {
			t.Errorf("Rendering(%+v, %q) = %s, want %s", tc.p, tc.font, got, tc.want)
		}
	}
	if got := (&Config{}).Rendering(Pattern{}, ""); got != (Rendering{}) {
		t.Errorf("zero Config: %v", got)
	}
	r := Rendering{Antialias: Off}.Or(Rendering{Antialias: On, HintStyle: HintFull, DPI: 96})
	if r.String() != "antialias=off hintstyle=full dpi=96" {
		t.Errorf("Or = %v", r)
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		g, s string
		want bool
	}{
		{"*", "", true},
		{"/usr/share/fonts/*", "/usr/share/fonts/a/b.ttf", true},
		{"*.pcf.gz", "/x/y.pcf.gz", true},
		{"*.pcf.gz", "/x/y.pcf", false},
		{"/a/?.ttf", "/a/b.ttf", true},
		{"/a/?.ttf", "/a/bc.ttf", false},
		{"a*b*c", "aXbYbZc", true},
		{"a*b*c", "aXbYbZ", false},
		{"", "", true},
		{"", "a", false},
		{"*", "*0", true}, // a star is a star, even facing a '*'
		{"a**?", "ab", true},
		{"*a?b*c", "xxaxbyc", true},
		{"*a?b*c", "xxaxxbc", false},
	}
	for _, tc := range cases {
		if got := globMatch(tc.g, tc.s); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v", tc.g, tc.s, got)
		}
	}
	c := mustParse(t, `<selectfont>
		<acceptfont><glob>/f/keep/*</glob></acceptfont>
		<rejectfont><glob>/f/*</glob><glob>~/junk/*</glob></rejectfont></selectfont>`)
	if c.Rejected("/f/keep/a.ttf") || !c.Rejected("/f/drop/a.ttf") || c.Rejected("/g/a.ttf") {
		t.Error("Rejected")
	}
}

func TestNormalizeLang(t *testing.T) {
	for in, want := range map[string]string{"ja_JP.UTF-8": "ja-jp", "zh-TW": "zh-tw", "C": "", "POSIX": "",
		"sr_RS@latin": "sr-rs", "": "", "en": "en"} {
		if got := NormalizeLang(in); got != want {
			t.Errorf("NormalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFCWeight(t *testing.T) {
	for in, want := range map[int]float64{1: 0, 100: 0, 400: 80, 450: 90, 700: 200, 1000: 215, 5000: 215} {
		if got := fcWeight(in); got != want {
			t.Errorf("fcWeight(%d) = %v, want %v", in, got, want)
		}
	}
}

func TestValueCap(t *testing.T) {
	// Each rule doubles the list; the cap keeps it bounded.
	var b strings.Builder
	for range 20 {
		b.WriteString(`<match><edit name="family" mode="append_last"><string>a</string><string>b</string><string>c</string><string>d</string></edit></match>`)
	}
	c := mustParse(t, b.String())
	q := Pattern{Families: []string{"x"}}.pattern()
	c.run(q, nil, false)
	if n := len(q["family"]); n > maxValues {
		t.Errorf("%d values", n)
	}
}

func TestEqualNoBlanks(t *testing.T) {
	names := []string{"", " ", "a", "A ", " a b", "AB", "a c", "K x", "\u212a X", "\xff", "\ufffd", "\u00e9 \u00c9", "\u00c9\u00e9"}
	for _, x := range names {
		for _, y := range names {
			want := strings.EqualFold(strings.ReplaceAll(x, " ", ""), strings.ReplaceAll(y, " ", ""))
			if got := equalNoBlanks(x, y); got != want {
				t.Errorf("equalNoBlanks(%q, %q) = %v, want %v", x, y, got, want)
			}
		}
	}
}

func TestZeroConfig(t *testing.T) {
	var c Config
	if got := c.Substitute(Pattern{Families: []string{"A", "a", "B"}}); !slices.Equal(got, []string{"A", "B"}) {
		t.Errorf("Substitute = %q", got)
	}
	if c.Rejected("/x") || c.Dirs() != nil || c.Files() != nil || c.Skipped() != nil {
		t.Error("zero Config not empty")
	}
}

func TestWorkBudget(t *testing.T) {
	// Many rules over a full family list: the budget ends the run.
	var b strings.Builder
	b.WriteString(`<match><edit name="family" mode="append_last">` + strings.Repeat("<string>f</string>", maxValues) + `</edit></match>`)
	for range 20000 {
		b.WriteString(`<match><test name="family" compare="eq"><string>zz</string></test><edit name="family" mode="append"><string>Hit</string></edit></match>`)
	}
	b.WriteString(`<match><edit name="family" mode="prepend_first"><string>Late</string></edit></match>`)
	c := mustParse(t, b.String())
	start := time.Now()
	got := c.Substitute(Pattern{Families: []string{"a"}})
	if slices.Contains(got, "Late") {
		t.Error("rule past the work budget applied")
	}
	t.Logf("%d rules in %v", len(c.rules), time.Since(start))
}

// bindingConf has rules with every binding, matched and not.
const bindingConf = `<fontconfig>
<match><test name="family"><string>One</string></test>
  <edit name="family" mode="prepend"><string>Weak Before</string></edit>
  <edit name="family" mode="prepend" binding="same"><string>Same Before</string></edit>
  <edit name="family" mode="append" binding="strong"><string>Strong After</string></edit></match>
<match><edit name="family" mode="append_last" binding="same"><string>Same Last</string></edit></match>
<match><edit name="family" mode="prepend_first" binding="same"><string>Same First</string></edit></match>
<alias binding="same"><family>Strong After</family><prefer><family>Of Strong</family></prefer></alias>
<alias binding="same"><family>Weak Before</family><accept><family>Of Weak</family></accept><default><family>Default Of Weak</family></default></alias>
<alias binding="strong"><family>Two</family><accept><family>Two Strong</family></accept></alias>
<alias><family>Two Strong</family><accept><family>Two</family><family>Two Weak</family></accept></alias>
<match><test name="family"><string>Three</string></test>
  <edit name="family" mode="assign" binding="same"><string>Three Same</string></edit></match>
</fontconfig>`

func TestSubstituteBound(t *testing.T) {
	c, err := Parse("/etc/fonts/fonts.conf", []byte(bindingConf))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		family       string
		strong, weak []string
	}{
		{"One", []string{"Same Before", "One", "Of Strong", "Strong After"},
			[]string{"Same First", "Weak Before", "Of Weak", "Same Last", "Default Of Weak"}},
		{"Two", []string{"Two", "Two Strong"}, []string{"Same First", "Two Weak", "Same Last"}},
		{"Three", []string{"Three Same"}, []string{"Same First", "Same Last"}},
	} {
		strong, weak := c.substituteBound(Pattern{Families: []string{tc.family}})
		if !slices.Equal(strong, tc.strong) || !slices.Equal(weak, tc.weak) {
			t.Errorf("%s:\n got %q, %q\nwant %q, %q", tc.family, strong, weak, tc.strong, tc.weak)
		}
	}
}
