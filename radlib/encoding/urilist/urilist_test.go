package urilist

import (
	"bytes"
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
		back, err := filePath(got, false, true)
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
		"FILE:///a%20b":          "/a b",
		"file:///a?b#c%zz":       "/a",
		"file:/short/form":       "/short/form",
	}
	for u, want := range ok {
		if got, err := filePath(u, false, true); err != nil || got != want {
			t.Errorf("filePath(%q) = %q, %v; want %q", u, got, err, want)
		}
	}
	for _, u := range []string{"https://x/y", "file://server/share", "file:rel", "file:///a%00b", "file:///%zz", "mailto:x",
		"file:///a%2Fb", "file:///tmp/x%2f..%2F..%2Fetc"} {
		if _, err := filePath(u, false, true); !errors.Is(err, ErrNotFile) {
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
		back, err := filePath(got, true, true)
		if err != nil || back != p {
			t.Errorf("filePath(%q) = %q, %v; want %q", got, back, err, p)
		}
	}
	if got, err := filePath("file:///C:", true, true); err != nil || got != `C:\` {
		t.Errorf("bare drive: %q %v", got, err)
	}
	for _, p := range []string{`rel\x`, `\x`, `C:x`} {
		if _, err := fileURI(p, true); !errors.Is(err, ErrNotFile) {
			t.Errorf("fileURI(%q): %v", p, err)
		}
	}
	if _, err := filePath("file:///home/x", true, true); !errors.Is(err, ErrNotFile) {
		t.Errorf("unix path on windows: %v", err)
	}
}

// TestWindowsHosts is issue #179 W6: on Windows a file URI's host
// became a UNC server whatever it was, so "." and "?" gave device paths
// (\\.\C:\x), and ParseClipboard, which promises to skip other hosts,
// returned network paths.
func TestWindowsHosts(t *testing.T) {
	for _, u := range []string{
		"file://./C:/x", "file://../C:/x", "file://..../x", "file://a:445/share/x",
		"file://[::1]/share/x", "file://a*b/share/x",
		"file://server@evil/share/x", "file://u:p@evil/share/x", "file://s\xffrv/share/x",
		"file://a\uff0eb/share/x", "file://a\u3002b/share/x", "file://a\uff1fb/share/x",
	} {
		if p, err := filePath(u, true, true); !errors.Is(err, ErrNotFile) {
			t.Errorf("filePath(%q) = %q, %v; want ErrNotFile", u, p, err)
		}
	}
	for _, p := range []string{`\\.\C:\x`, `\\?\C:\x`, `\\?\UNC\s\x`, `\\..\x`, `\\a:1\x`, "\\\\s\xffrv\\x", "\\\\a\uff0eb\\x", `\\a@b\x`} {
		if u, err := fileURI(p, true); !errors.Is(err, ErrNotFile) {
			t.Errorf("fileURI(%q) = %q, %v; want ErrNotFile", p, u, err)
		}
	}
	// Userinfo is outside RFC 8089's file-auth on every system, so it is
	// refused on the Unix path too.
	for _, u := range []string{"file://u@localhost/x", "file://u@/x"} {
		if p, err := filePath(u, false, true); !errors.Is(err, ErrNotFile) {
			t.Errorf("filePath(%q, unix) = %q, %v; want ErrNotFile", u, p, err)
		}
	}
	// A real server name is a UNC path for FilePath, but not for the
	// clipboard mapper, on any system.
	if p, err := filePath("file://server/share/x", true, true); err != nil || p != `\\server\share\x` {
		t.Errorf("UNC: %q %v", p, err)
	}
	for _, win := range []bool{false, true} {
		for _, u := range []string{"file://server/share/x", "file://./C:/x"} {
			if p, err := filePath(u, win, false); !errors.Is(err, ErrNotFile) {
				t.Errorf("clipboard mapper (win %v) %q = %q, %v; want ErrNotFile", win, u, p, err)
			}
		}
		if p, err := filePath("file://localhost/C:/x", win, false); win && (err != nil || p != `C:\x`) {
			t.Errorf("localhost drive: %q %v", p, err)
		}
	}
	if !windows {
		if f, err := ParseClipboard([]byte("file://server/share/x\r\nfile:///tmp/a\r\n"), nil, nil, nil); err != nil || !reflect.DeepEqual(f.Paths, []string{"/tmp/a"}) {
			t.Errorf("ParseClipboard: %q %v", f.Paths, err)
		}
	}
}

// TestNegativeMaxURIs checks the limits rule: zero is the default and
// a negative value is no limit (issue #179 W2).
func TestNegativeMaxURIs(t *testing.T) {
	in := bytes.Repeat([]byte("file:///a\n"), DefaultMaxURIs+1)
	if _, err := Parse(in, &Options{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zero: %v, want ErrTooLarge", err)
	}
	if got, err := Parse(in, &Options{MaxURIs: -1}); err != nil || len(got) != DefaultMaxURIs+1 {
		t.Errorf("negative: %d URIs, %v", len(got), err)
	}
}

func TestClipboardRoundTrip(t *testing.T) {
	paths, prefix := []string{"/home/me/iCloud Drive/My Doc.pdf", "/tmp/x#1.txt"}, "cut\nfile:///home/me/iCloud%20Drive/"
	if windows {
		paths, prefix = []string{`C:\Users\me\iCloud Drive\My Doc.pdf`, `C:\tmp\x#1.txt`}, "cut\nfile:///C:/Users/me/iCloud%20Drive/"
	}
	f := Files{Paths: paths, Cut: true}
	list, err := f.URIList()
	if err != nil {
		t.Fatal(err)
	}
	gnome, err := f.GNOME()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gnome), prefix) || strings.HasSuffix(string(gnome), "\n") {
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
				p, err := filePath(u, win, true)
				if err != nil {
					continue
				}
				u2, err := fileURI(p, win)
				if err != nil {
					t.Fatalf("fileURI(filePath(%q) = %q): %v", u, p, err)
				}
				if p2, err := filePath(u2, win, true); err != nil || p2 != p {
					t.Fatalf("path round trip %q -> %q -> %q -> %q (%v)", u, p, u2, p2, err)
				}
			}
		}
		_, _ = ParseClipboard(b, b, b, opt)
	})
}

// TestFilePathLocalOnly is issue #203: the LocalOnly option refuses
// non-local hosts (UNC paths on Windows) and leaves local URIs alone.
// The Windows path forms run on every system through filePath.
func TestFilePathLocalOnly(t *testing.T) {
	type tc struct {
		uri  string
		win  bool
		unc  string // want with UNC allowed ("" = ErrNotFile)
		only string // want with LocalOnly ("" = ErrNotFile)
	}
	for _, c := range []tc{
		{"file://server/share/x", true, `\\server\share\x`, ""},
		{"file://SERVER/share/x", true, `\\SERVER\share\x`, ""},
		{"file://server/share/x", false, "", ""},
		{"file:///C:/Users/me/a%20b.txt", true, `C:\Users\me\a b.txt`, `C:\Users\me\a b.txt`},
		{"file://localhost/C:/x", true, `C:\x`, `C:\x`},
		{"file://127.0.0.1/C:/x", true, `\\127.0.0.1\C:\x`, ""},
		{"file://LOCALHOST./C:/x", true, `\\LOCALHOST.\C:\x`, ""}, // trailing dot is not "localhost"
		{"file:///C:", true, `C:\`, `C:\`},
		{"file://./C:/x", true, "", ""},
		{"file://u@server/share/x", true, "", ""},
		{"file:///etc/x", false, "/etc/x", "/etc/x"},
		{"file://localhost/etc/x", false, "/etc/x", "/etc/x"},
	} {
		for _, only := range []bool{false, true} {
			want := c.unc
			if only {
				want = c.only
			}
			got, err := filePath(c.uri, c.win, !only)
			if want == "" {
				if !errors.Is(err, ErrNotFile) {
					t.Errorf("filePath(%q, win %v, localOnly %v) = %q, %v; want ErrNotFile", c.uri, c.win, only, got, err)
				}
			} else if err != nil || got != want {
				t.Errorf("filePath(%q, win %v, localOnly %v) = %q, %v; want %q", c.uri, c.win, only, got, err, want)
			}
		}
	}
	// The option wiring, on every host: nil and zero options allow a UNC
	// path on Windows as FilePath does, LocalOnly refuses it.
	for _, o := range []*PathOptions{nil, {}} {
		if p, err := filePathWith("file://server/share/x", true, o); err != nil || p != `\\server\share\x` {
			t.Errorf("filePathWith(windows, %v) = %q, %v; want the UNC path", o, p, err)
		}
		if p, err := filePathWith("file://server/share/x", false, o); !errors.Is(err, ErrNotFile) {
			t.Errorf("filePathWith(unix, %v) = %q, %v; want ErrNotFile", o, p, err)
		}
	}
	for _, win := range []bool{true, false} {
		if p, err := filePathWith("file://server/share/x", win, &PathOptions{LocalOnly: true}); !errors.Is(err, ErrNotFile) {
			t.Errorf("filePathWith(win %v, LocalOnly) = %q, %v; want ErrNotFile", win, p, err)
		}
	}
	// The exported function agrees with FilePath for nil and zero options.
	for _, o := range []*PathOptions{nil, {}} {
		a, errA := FilePath("file://server/share/x")
		b, errB := FilePathWith("file://server/share/x", o)
		if a != b || (errA == nil) != (errB == nil) {
			t.Errorf("FilePathWith(%v) = %q, %v; FilePath = %q, %v", o, b, errB, a, errA)
		}
	}
	if p, err := FilePathWith("file://server/share/x", &PathOptions{LocalOnly: true}); !errors.Is(err, ErrNotFile) {
		t.Errorf("LocalOnly remote host = %q, %v; want ErrNotFile", p, err)
	}
}
