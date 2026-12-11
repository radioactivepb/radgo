package urilist

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	in := "# comment\r\nfile:///a%20b\r\n\r\n  https://example.com/x  \nfile:///c"
	got, err := Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"file:///a%20b", "https://example.com/x", "file:///c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if got, err := Parse(nil, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty: %q %v", got, err)
	}
}

func TestParseLimit(t *testing.T) {
	in := []byte(strings.Repeat("file:///x\n", 4))
	if _, err := Parse(in, &Options{MaxURIs: 3}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err=%v", err)
	}
	if got, err := Parse(in, &Options{MaxURIs: 4}); err != nil || len(got) != 4 {
		t.Fatalf("at limit: %d %v", len(got), err)
	}
}

func TestFormat(t *testing.T) {
	b, err := Format([]string{"file:///a", "https://x/"})
	if err != nil || string(b) != "file:///a\r\nhttps://x/\r\n" {
		t.Fatalf("%q %v", b, err)
	}
	for _, bad := range []string{"", "#x", "a\nb", "a\rb", " a", "a\x00"} {
		if _, err := Format([]string{bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err=%v", bad, err)
		}
	}
}

func TestFileURIUnix(t *testing.T) {
	cases := map[string]string{
		"/home/me/My Doc.pdf": "file:///home/me/My%20Doc.pdf",
		"/tmp/x#1?.txt":       "file:///tmp/x%231%3F.txt",
		"/tmp/100%":           "file:///tmp/100%25",
		"/é":                  "file:///%C3%A9",
		"/":                   "file:///",
	}
	for p, want := range cases {
		got, err := fileURI(p, false)
		if err != nil || got != want {
			t.Errorf("fileURI(%q) = %q, %v; want %q", p, got, err, want)
		}
		back, err := filePath(got, false)
		if err != nil || back != p {
			t.Errorf("filePath(%q) = %q, %v; want %q", got, back, err, p)
		}
	}
	if _, err := fileURI("rel/x", false); !errors.Is(err, ErrNotFile) {
		t.Errorf("relative: %v", err)
	}
}

func TestFilePathUnix(t *testing.T) {
	ok := map[string]string{
		"file://localhost/etc/x": "/etc/x",
		"FILE:///a%2Fb":          "/a/b",
		"file:/short/form":       "/short/form",
	}
	for u, want := range ok {
		if got, err := filePath(u, false); err != nil || got != want {
			t.Errorf("filePath(%q) = %q, %v; want %q", u, got, err, want)
		}
	}
	for _, u := range []string{"https://x/y", "file://server/share", "file:rel", "file:///a%00b", "file:///%zz", "mailto:x"} {
		if _, err := filePath(u, false); !errors.Is(err, ErrNotFile) {
			t.Errorf("filePath(%q): err=%v", u, err)
		}
	}
}

func TestWindowsMapping(t *testing.T) {
	cases := map[string]string{
		`C:\Users\me\a b.txt`:  "file:///C:/Users/me/a%20b.txt",
		`d:\`:                  "file:///d:/",
		`\\server\share\x.doc`: "file://server/share/x.doc",
	}
	for p, want := range cases {
		got, err := fileURI(p, true)
		if err != nil || got != want {
			t.Errorf("fileURI(%q) = %q, %v; want %q", p, got, err, want)
		}
		back, err := filePath(got, true)
		if err != nil || back != p {
			t.Errorf("filePath(%q) = %q, %v; want %q", got, back, err, p)
		}
	}
	if got, err := filePath("file:///C:", true); err != nil || got != `C:\` {
		t.Errorf("bare drive: %q %v", got, err)
	}
	for _, p := range []string{`rel\x`, `\x`, `C:x`} {
		if _, err := fileURI(p, true); !errors.Is(err, ErrNotFile) {
			t.Errorf("fileURI(%q): %v", p, err)
		}
	}
	if _, err := filePath("file:///home/x", true); !errors.Is(err, ErrNotFile) {
		t.Errorf("unix path on windows: %v", err)
	}
}

func TestClipboardRoundTrip(t *testing.T) {
	f := Files{Paths: []string{"/home/me/iCloud Drive/My Doc.pdf", "/tmp/x#1.txt"}, Cut: true}
	list, err := f.URIList()
	if err != nil {
		t.Fatal(err)
	}
	gnome, err := f.GNOME()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gnome), "cut\nfile:///home/me/iCloud%20Drive/") || strings.HasSuffix(string(gnome), "\n") {
		t.Fatalf("gnome payload %q", gnome)
	}
	for name, got := range map[string]func() (Files, error){
		"gnome only": func() (Files, error) { return ParseClipboard(nil, gnome, nil, nil) },
		"list+kde":   func() (Files, error) { return ParseClipboard(list, nil, f.KDECut(), nil) },
		"all":        func() (Files, error) { return ParseClipboard(list, gnome, f.KDECut(), nil) },
	} {
		g, err := got()
		if err != nil || !reflect.DeepEqual(g, f) {
			t.Errorf("%s: %+v %v", name, g, err)
		}
	}
	copied := Files{Paths: f.Paths}
	g, _ := copied.GNOME()
	if got, _ := ParseClipboard(list, g, copied.KDECut(), nil); got.Cut {
		t.Fatal("copy read as cut")
	}
	if got, _ := ParseClipboard([]byte("https://example.com/\n"), nil, nil, nil); len(got.Paths) != 0 {
		t.Fatalf("web link read as file: %q", got.Paths)
	}
	if _, err := ParseClipboard(nil, []byte("copy\nfile:///a\nfile:///b"), nil, &Options{MaxURIs: 1}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("gnome limit: %v", err)
	}
	if _, err := (Files{Paths: []string{"rel"}}).GNOME(); !errors.Is(err, ErrNotFile) {
		t.Fatalf("relative path: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("# c\r\nfile:///a%20b\r\nhttps://x\n"), 0)
	f.Add([]byte("cut\nfile:///x"), 1)
	f.Fuzz(func(t *testing.T, b []byte, max int) {
		opt := &Options{MaxURIs: max % 64}
		uris, err := Parse(b, opt)
		if err != nil {
			if !errors.Is(err, ErrTooLarge) {
				t.Fatal(err)
			}
			return
		}
		out, err := Format(uris)
		if err != nil {
			t.Fatalf("Format(Parse) failed: %v", err)
		}
		again, err := Parse(out, opt)
		if err != nil || !reflect.DeepEqual(again, uris) {
			t.Fatalf("round trip: %q != %q (%v)", again, uris, err)
		}
		for _, u := range uris {
			for _, win := range []bool{false, true} {
				p, err := filePath(u, win)
				if err != nil {
					continue
				}
				u2, err := fileURI(p, win)
				if err != nil {
					t.Fatalf("fileURI(filePath(%q) = %q): %v", u, p, err)
				}
				if p2, err := filePath(u2, win); err != nil || p2 != p {
					t.Fatalf("path round trip %q -> %q -> %q -> %q (%v)", u, p, u2, p2, err)
				}
			}
		}
		_, _ = ParseClipboard(b, b, b, opt)
	})
}
