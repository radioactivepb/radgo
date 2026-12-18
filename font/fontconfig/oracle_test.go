package fontconfig

import (
	"os"
	"os/exec"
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
			cfg.run(q, false)
			r := renderingOf(q)
			if gotR, wantR := renderLine(r), strings.TrimSpace(rendLine); gotR != wantR {
				t.Errorf("%s:lang=%s rendering\n got %s\nwant %s", g, lang, gotR, wantR)
			}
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
