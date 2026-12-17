package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb"
)

func sym(name string) uint32 { return xkb.KeysymFromName(name) }

func feed(t *testing.T, s *State, names ...string) (Result, string) {
	t.Helper()
	var r Result
	var text string
	for _, n := range names {
		r, text = s.Feed(sym(n))
	}
	return r, text
}

const sample = `
# comment
<dead_acute> <e>             : "é"   eacute
<Multi_key> <a> <e>          : "æ"   ae
<Multi_key> <o> <c>          : "©"
<Multi_key> <less> <3>       : "\xe2\x99\xa5"
<Multi_key> <q> <q>          : quotedbl
<Multi_key> <s> <s>          : "\"\\"
<Multi_key> !Shift <x>       : "skipped"
`

func TestParseAndFeed(t *testing.T) {
	var tb Table
	if err := tb.Parse(strings.NewReader(sample)); err != nil {
		t.Fatal(err)
	}
	s := tb.NewState()
	cases := []struct {
		keys []string
		res  Result
		text string
	}{
		{[]string{"dead_acute", "e"}, Composed, "é"},
		{[]string{"Multi_key", "a", "e"}, Composed, "æ"},
		{[]string{"Multi_key", "less", "3"}, Composed, "♥"},
		{[]string{"Multi_key", "q", "q"}, Composed, `"`},
		{[]string{"Multi_key", "s", "s"}, Composed, `"\`},
		{[]string{"Multi_key", "a"}, Composing, ""},
		{[]string{"z"}, Cancelled, ""}, // ends the Multi_key a above
		{[]string{"z"}, Ignored, ""},
	}
	for _, c := range cases {
		if r, text := feed(t, s, c.keys...); r != c.res || text != c.text {
			t.Errorf("%v = %v %q, want %v %q", c.keys, r, text, c.res, c.text)
		}
	}
	if r, _ := feed(t, s, "Multi_key", "x"); r != Cancelled {
		t.Errorf("modifier line wasn't skipped: %v", r)
	}
}

func TestIncludeAndOverride(t *testing.T) {
	unixPaths(t)
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	os.WriteFile(base, []byte(`<Multi_key> <a> <e> : "æ"`+"\n"+`<Multi_key> <o> <c> : "©"`+"\n"), 0o644)
	user := filepath.Join(dir, "XCompose")
	os.WriteFile(user, []byte(`include "`+base+`"`+"\n"+`<Multi_key> <a> <e> : "ä"`+"\n"), 0o644)
	t.Setenv("XCOMPOSEFILE", user)
	tb, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	s := tb.NewState()
	if _, text := feed(t, s, "Multi_key", "a", "e"); text != "ä" {
		t.Errorf("override: %q", text)
	}
	if _, text := feed(t, s, "Multi_key", "o", "c"); text != "©" {
		t.Errorf("include: %q", text)
	}
}

func TestSystemTable(t *testing.T) {
	if SystemFile("en_US.utf8") == "" {
		t.Skip("no system Compose tables")
	}
	t.Setenv("XCOMPOSEFILE", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LANG", "en_US.utf8")
	start := time.Now()
	tb, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("loaded system table in %v", time.Since(start))
	s := tb.NewState()
	for keys, want := range map[string]string{
		"dead_acute e":      "é",
		"dead_diaeresis u":  "ü",
		"dead_tilde n":      "ñ",
		"dead_circumflex o": "ô",
		"dead_grave a":      "à",
		"Multi_key o c":     "©",
		"Multi_key e equal": "€",
		"dead_acute space":  "'",
	} {
		if _, text := feed(t, s, strings.Fields(keys)...); text != want {
			t.Errorf("%s = %q, want %q", keys, text, want)
		}
	}
}

func TestSystemFileIsUTF8(t *testing.T) {
	want := SystemFile("en_US.UTF-8")
	if want == "" {
		t.Skip("no system Compose tables")
	}
	for _, loc := range []string{"C", "POSIX", "en_US", "en_US.ISO-8859-1", "en_US.utf8", "xx_YY.whatever"} {
		if got := SystemFile(loc); !strings.Contains(got, "UTF-8") {
			t.Errorf("%s -> %s, want a UTF-8 table", loc, got)
		}
	}
}
