package fontconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestOracleFcPattern compares Substitute and Rendering with fontconfig's
// own config substitution (fc-pattern -c) on this machine's
// configuration. It is skipped where fc-pattern is not installed. Both
// run with the test's environment (IsolatedMain points HOME at an empty
// directory, so only the system configuration is compared).
func TestOracleFcPattern(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Files()) == 0 {
		t.Skip("no system fonts.conf")
	}
	t.Logf("%d files, %d rules, %d skipped", len(cfg.Files()), len(cfg.rules), len(cfg.Skipped()))
	const format = "%{family}\n%{antialias}|%{hinting}|%{autohint}|%{embeddedbitmap}|%{hintstyle}|%{rgba}|%{lcdfilter}|%{dpi}"
	generics := []string{"sans-serif", "serif", "monospace", "system-ui", "emoji", "math", "cursive", "fantasy",
		"sans", "mono", "Helvetica", "Arial", "Times New Roman", "Courier New", "Cantarell", "DejaVu Sans", "Unknown Family"}
	langs := []string{"en", "ja", "zh-cn", "zh-tw", "zh-hk", "ko", "ar", "fa", "he", "ru", "el", "th", "hi", "bn", "ta", "ur", "vi", "und-zsye"}
	if testing.Short() {
		generics, langs = generics[:6], []string{"en", "ja", "zh-tw", "ar"}
	}
	for _, g := range generics {
		for _, lang := range langs {
			// "-" ends a family name in fontconfig's pattern syntax.
			name := strings.NewReplacer("-", `\-`, ":", `\:`, ",", `\,`).Replace(g)
			cmd := exec.Command(bin, "-c", "--format", format, name+":lang="+lang)
			// fontconfig adds the locale's language after the one asked
			// for; make it the same so both see one language.
			cmd.Env = append(os.Environ(), "FC_LANG="+lang)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("fc-pattern %s:lang=%s: %v", g, lang, err)
			}
			famLine, rendLine, _ := strings.Cut(string(out), "\n")
			var want []string
			for _, f := range strings.Split(famLine, ",") {
				if f != "" && !slices.ContainsFunc(want, func(s string) bool { return strings.EqualFold(s, f) }) {
					want = append(want, f)
				}
			}
			p := Pattern{Families: []string{g}, Lang: lang}
			got := cfg.Substitute(p)
			if !slices.Equal(got, want) {
				t.Errorf("%s:lang=%s\n got %q\nwant %q", g, lang, got, want)
			}
			// fc-pattern runs the pattern rules only.
			q := p.pattern()
			cfg.run(q, nil, false)
			r := renderingOf(q)
			if gotR, wantR := renderLine(r), strings.TrimSpace(rendLine); gotR != wantR {
				t.Errorf("%s:lang=%s rendering\n got %s\nwant %s", g, lang, gotR, wantR)
			}
		}
	}
}

// TestOracleRelativeInclude compares a top-level file outside the system
// directory that includes the system's, whose <include>conf.d</include>
// fontconfig finds in its built-in directory (#153).
func TestOracleRelativeInclude(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	system := "/etc/fonts/fonts.conf"
	if _, err := os.Stat(system); err != nil {
		t.Skip("no " + system)
	}
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if err := os.WriteFile(file, []byte("<fontconfig><include>"+system+"</include></fontconfig>"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FONTCONFIG_FILE", file)
	t.Setenv("FC_LANG", "en")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"sans-serif", "serif", "monospace"} {
		out, err := exec.Command(bin, "-c", "--format", "%{family}", strings.ReplaceAll(g, "-", `\-`)+":lang=en").Output()
		if err != nil {
			t.Fatalf("fc-pattern %s: %v", g, err)
		}
		var want []string
		for _, f := range strings.Split(strings.TrimSpace(string(out)), ",") {
			if f != "" && !slices.ContainsFunc(want, func(s string) bool { return strings.EqualFold(s, f) }) {
				want = append(want, f)
			}
		}
		if got := cfg.Substitute(Pattern{Families: []string{g}, Lang: "en"}); !slices.Equal(got, want) {
			t.Errorf("%s\n got %q\nwant %q", g, got, want)
		}
	}
}

// TestOracleBindings compares the bindings of the resulting families with
// those fc-pattern prints without a format, as "Name"(s) or "Name"(w).
func TestOracleBindings(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if err := os.WriteFile(file, []byte(bindingConf), 0o644); err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`"([^"]*)"\((.)\)`)
	for _, conf := range []string{"", file} { // the system's, the test's
		if conf != "" {
			t.Setenv("FONTCONFIG_FILE", conf)
		}
		cfg, err := Load(nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Files()) == 0 {
			continue
		}
		for _, g := range []string{"sans-serif", "monospace", "emoji", "Helvetica", "Arial", "Courier New", "Unknown Family", "One", "Two", "Three"} {
			for _, lang := range []string{"en", "ja", "ar"} {
				cmd := exec.Command(bin, "-c", strings.ReplaceAll(g, "-", `\-`)+":lang="+lang)
				cmd.Env = append(os.Environ(), "FC_LANG="+lang)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("fc-pattern %s:lang=%s: %v", g, lang, err)
				}
				var strong, weak []string
				for _, line := range strings.Split(string(out), "\n") {
					if !strings.HasPrefix(line, "\tfamily:") {
						continue
					}
					found := name.FindAllStringSubmatch(line, -1)
					for _, b := range []string{"s", "w"} {
						list := &strong
						if b == "w" {
							list = &weak
						}
						for _, m := range found {
							same := func(s string) bool { return strings.EqualFold(s, m[1]) }
							if m[2] == b && !slices.ContainsFunc(strong, same) && !slices.ContainsFunc(weak, same) {
								*list = append(*list, m[1])
							}
						}
					}
				}
				gs, gw := cfg.substituteBound(Pattern{Families: []string{g}, Lang: lang})
				if !slices.Equal(gs, strong) || !slices.Equal(gw, weak) {
					t.Errorf("%q %s:lang=%s\n got %q, %q\nwant %q, %q", conf, g, lang, gs, gw, strong, weak)
				}
			}
		}
	}
}

// TestOracleNotFirst compares qual="not_first" with fc-pattern (#154).
func TestOracleNotFirst(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if err := os.WriteFile(file, []byte(notFirstConf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FONTCONFIG_FILE", file)
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"B", "B,A", "B,A,B", "A,B", "A,B,C", "A,B,C,B", "A"} {
		out, err := exec.Command(bin, "-c", "--format", "%{family}", in).Output()
		if err != nil {
			t.Fatalf("fc-pattern %s: %v", in, err)
		}
		var want []string
		for _, f := range strings.Split(strings.TrimSpace(string(out)), ",") {
			if !slices.Contains(want, f) {
				want = append(want, f)
			}
		}
		if got := cfg.Substitute(Pattern{Families: strings.Split(in, ",")}); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

// TestOracleEditPlace compares where edits land with fc-pattern (#182).
func TestOracleEditPlace(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	file := filepath.Join(t.TempDir(), "fonts.conf")
	t.Setenv("FONTCONFIG_FILE", file)
	for _, tc := range editPlaceCases {
		conf := "<fontconfig><match>" + tc.rule + "</match></fontconfig>"
		if err := os.WriteFile(file, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, "-c", "--format", "%{family}", tc.in).Output()
		if err != nil {
			t.Fatalf("%s: fc-pattern %s: %v", tc.rule, tc.in, err)
		}
		got := cfg.Substitute(Pattern{Families: strings.Split(tc.in, ",")})
		if want := strings.TrimSpace(string(out)); strings.Join(got, ",") != want {
			t.Errorf("%s on %s: got %q, want %q", tc.rule, tc.in, got, want)
		}
	}
}

// TestOracleRuleOrder compares tests between edits and in <alias> with
// fc-pattern (#396).
func TestOracleRuleOrder(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-pattern")
	if err != nil {
		t.Skip("fc-pattern not installed")
	}
	file := filepath.Join(t.TempDir(), "fonts.conf")
	t.Setenv("FONTCONFIG_FILE", file)
	for _, tc := range orderCases {
		if err := os.WriteFile(file, []byte("<fontconfig>"+tc.rules+"</fontconfig>"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, "-c", "--format", "%{family}", tc.in).Output()
		if err != nil {
			t.Fatalf("%s: fc-pattern %s: %v", tc.rules, tc.in, err)
		}
		got := cfg.Substitute(Pattern{Families: strings.Split(tc.in, ",")})
		if want := strings.TrimSpace(string(out)); strings.Join(got, ",") != want {
			t.Errorf("%s on %s: got %q, want %q", tc.rules, tc.in, got, want)
		}
	}
}

// TestOracleFontRulePatternTests compares font rules that test the
// pattern with fc-match (#396), which needs a font to match.
func TestOracleFontRulePatternTests(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fontconfig is not the platform's font configuration")
	}
	bin, err := exec.LookPath("fc-match")
	if err != nil {
		t.Skip("fc-match not installed")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "fonts.conf")
	t.Setenv("FONTCONFIG_FILE", file)
	for _, tc := range fontTestCases {
		conf := "<fontconfig><dir>/usr/share/fonts</dir><cachedir>" + filepath.Join(dir, "cache") + "</cachedir>" + tc.rules + "</fontconfig>"
		if err := os.WriteFile(file, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(nil)
		if err != nil {
			t.Fatal(err)
		}
		name := tc.in.Families[0]
		if tc.in.Lang != "" {
			name += ":lang=" + tc.in.Lang
		}
		cmd := exec.Command(bin, "--format", "%{family[0]}|%{rgba}", name)
		cmd.Env = append(os.Environ(), "FC_LANG=en")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: fc-match %s: %v", tc.rules, name, err)
		}
		face, got, _ := strings.Cut(string(out), "|")
		if face == "" {
			t.Skip("no font in /usr/share/fonts")
		}
		want := ""
		if r := cfg.Rendering(tc.in, face).Subpixel; r != SubpixelUnset {
			want = strconv.Itoa(int(r) - 1)
		}
		if got != want {
			t.Errorf("%s on %s (%s): rgba %q, fc-match %q", tc.rules, name, face, want, got)
		}
	}
}

// renderLine formats r as fc-pattern's format line above: unset values
// are empty, booleans True/False, constants their numbers.
func renderLine(r Rendering) string {
	sw := func(s Switch) string {
		return [...]string{"", "True", "False"}[s]
	}
	num := func(v, unset uint8) string {
		if v == unset {
			return ""
		}
		return string(rune('0' + v - 1))
	}
	dpi := ""
	if r.DPI != 0 {
		dpi = strconv.FormatFloat(r.DPI, 'f', -1, 64)
	}
	return strings.Join([]string{sw(r.Antialias), sw(r.Hinting), sw(r.Autohint), sw(r.EmbeddedBitmap),
		num(uint8(r.HintStyle), 0), num(uint8(r.Subpixel), 0), num(uint8(r.LCDFilter), 0), dpi}, "|")
}
