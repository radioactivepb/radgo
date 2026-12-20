package compose

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// unixPaths skips a test that writes Unix paths into Compose files or
// relies on $HOME being the home folder. Compose tables are an X11 and
// Wayland (Linux and BSD) feature: on Windows a quoted path's backslashes
// are Compose escapes and os.UserHomeDir reads USERPROFILE, not HOME.
func unixPaths(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Compose files and $HOME are Unix-only")
	}
}

func TestExpand(t *testing.T) {
	unixPaths(t)
	t.Setenv("HOME", "/home/x")
	for in, want := range map[string]string{
		"%H/.XCompose":           "/home/x/.XCompose",
		"%S/en_US.UTF-8/Compose": systemDir + "/en_US.UTF-8/Compose",
		"100%%":                  "100%",
		"plain":                  "plain",
		"trailing%":              "trailing%",
		"%Q":                     "",
	} {
		if got := expand(in); got != want {
			t.Errorf("expand(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "")
	t.Setenv("LANG", "")
	if l := locale(); l != "C" {
		t.Errorf("locale with nothing set = %q", l)
	}
	t.Setenv("LC_CTYPE", "de_DE.UTF-8")
	if l := locale(); l != "de_DE.UTF-8" {
		t.Errorf("locale = %q", l)
	}
	if sys := SystemFile(locale()); sys != "" {
		if got := expand("%L"); got != sys {
			t.Errorf("expand(%%L) = %q, want %q", got, sys)
		}
	}
}

func TestIncludes(t *testing.T) {
	unixPaths(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	inner := filepath.Join(dir, "inner")
	os.WriteFile(inner, []byte("<Multi_key> <x> : \"×\"\n"), 0o644)
	outer := filepath.Join(dir, "outer")
	os.WriteFile(outer, []byte("include \"%H/inner\"\ninclude \"/no/such/file\"\ninclude \"%Q\"\ninclude bad\n<Multi_key> <y> : \"¥\"\n"), 0o644)
	tbl := &Table{}
	if err := tbl.loadFile(outer, 0); err != nil {
		t.Fatal(err)
	}
	if _, text := feed(t, tbl.NewState(), "Multi_key", "x"); text != "×" {
		t.Errorf("included entry: %q", text)
	}
	if _, text := feed(t, tbl.NewState(), "Multi_key", "y"); text != "¥" {
		t.Errorf("own entry: %q", text)
	}
	// A file that includes itself stops at the depth limit.
	loop := filepath.Join(dir, "loop")
	os.WriteFile(loop, []byte("include \""+loop+"\"\n"), 0o644)
	if err := (&Table{}).loadFile(loop, 0); err != nil {
		t.Errorf("self include: %v", err)
	}
	if err := (&Table{}).loadFile(loop, 9); err == nil || !strings.Contains(err.Error(), "too deep") {
		t.Errorf("depth limit: %v", err)
	}
	if err := (&Table{}).loadFile("/no/such/file", 0); err == nil {
		t.Error("loaded a missing file")
	}
}

func TestLoadCandidates(t *testing.T) {
	unixPaths(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XCOMPOSEFILE", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	// ~/.config/XCompose is used when nothing else is there.
	os.MkdirAll(filepath.Join(dir, ".config"), 0o755)
	os.WriteFile(filepath.Join(dir, ".config", "XCompose"), []byte("<Multi_key> <q> : \"Q!\"\n"), 0o644)
	tbl, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, text := feed(t, tbl.NewState(), "Multi_key", "q"); text != "Q!" {
		t.Errorf("got %q", text)
	}
	// $XDG_CONFIG_HOME/XCompose.
	x := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", x)
	os.WriteFile(filepath.Join(x, "XCompose"), []byte("<Multi_key> <q> : \"xdg\"\n"), 0o644)
	tbl, _ = Load()
	if _, text := feed(t, tbl.NewState(), "Multi_key", "q"); text != "xdg" {
		t.Errorf("got %q", text)
	}
	// ~/.XCompose wins over that.
	os.WriteFile(filepath.Join(dir, ".XCompose"), []byte("<Multi_key> <q> : \"home\"\n"), 0o644)
	tbl, _ = Load()
	if _, text := feed(t, tbl.NewState(), "Multi_key", "q"); text != "home" {
		t.Errorf("got %q", text)
	}
}

func TestQuotedEscapes(t *testing.T) {
	tbl := &Table{}
	tbl.Parse(strings.NewReader(`<Multi_key> <a> : "\x41\101\"\\\n"
<Multi_key> <b> : "\xzz"
<Multi_key> <c> : "unterminated
<Multi_key> <d> : keysym_only
<Ctrl> <e> : "skipped modifier form"
<Multi_key> <nosuchkeysym> : "x"
no colon here
`))
	if _, text := feed(t, tbl.NewState(), "Multi_key", "a"); text != "AA\"\\\n" {
		t.Errorf("escapes: %q", text)
	}
	if _, text := feed(t, tbl.NewState(), "Multi_key", "d"); text != "" {
		t.Errorf("keysym-only result: %q", text)
	}
}
