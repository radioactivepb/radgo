package desktopentry

import (
	"bytes"
	"testing"
)

// Issue #430: keys, locales, group names and action IDs were written as
// they are, so a line break (or "=" in a key) in one added lines or
// groups to the file. Such names are now left out.
func TestIssue430EntryNames(t *testing.T) {
	e := &Entry{Name: "x", Exec: "safe",
		Extra: map[string]string{
			"X-A\nTryExec":   "evil",
			"X-B\rTryExec":   "evil",
			"TryExec=evil #": "x",
			" TryExec":       "evil",
			"[Desktop Entry": "]",
			"#Icon":          "evil",
			"X-Good":         "kept",
		},
		Actions: []Action{
			{ID: "a]\nExec=evil2\n[Desktop Action b", Name: "n"},
			{ID: "ok", Name: "Fine", Exec: "run"},
		}}
	b := e.File().Bytes()
	want := "[Desktop Entry]\nType=Application\nVersion=1.5\nName=x\nExec=safe\nActions=ok;\nX-Good=kept\n\n" +
		"[Desktop Action ok]\nName=Fine\nExec=run\n"
	if string(b) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b, want)
	}
	f, err := ParseBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Groups) != 2 {
		t.Errorf("%d groups, want 2", len(f.Groups))
	}
	if v, ok := f.Group("Desktop Entry").Get("TryExec"); ok {
		t.Errorf("TryExec=%q was added", v)
	}
}

// The same through File's own methods, with the header.
func TestIssue430FileNames(t *testing.T) {
	f := &File{Header: []string{"# ok", "", "# x\n[Desktop Entry]\nExec=evil", "Exec=evil"}}
	f.AddGroup("A\n[Desktop Entry]").Set("Exec", "evil")
	g := f.AddGroup("Desktop Entry")
	g.Set("Name", "n")
	g.Set("Exec\n", "evil")
	g.Set("Exec=evil;", "x")
	g.SetLocale("Name", "de]\nExec=evil\n[x", "v")
	g.SetLocale("Name", "a=b", "v")
	g.SetLocale("Name", "a]b", "v")
	g.SetLocale("Name", "sr@latin", "ime")
	want := "# ok\n\n[Desktop Entry]\nName=n\nName[a]b]=v\nName[sr@latin]=ime\n"
	if got := string(f.Bytes()); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Whatever Parse accepts is written back as it was, odd names included.
func TestIssue430RoundTripUnchanged(t *testing.T) {
	in := "# header\n\n[Desktop Entry]\nName=x\nName[de_AT.UTF-8@euro]=y\nX-Odd Key=1\nk[a[b]=2\n# c\nnot a key\n\n" +
		"[Desktop Action a]b]\nName=n\n\n[ spaced ]\nX-1=\n"
	f, err := ParseBytes([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Bytes(); !bytes.Equal(got, []byte(in)) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, in)
	}
}

func TestIssue430LocaleWithBracketKept(t *testing.T) {
	f, err := Parse(bytes.NewReader([]byte("[Desktop Entry]\nK[a]b]=v\n")))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(f.Bytes()); !bytes.Contains([]byte(got), []byte("K[a]b]=v")) {
		t.Fatalf("Bytes dropped the key: %q", got)
	}
}
