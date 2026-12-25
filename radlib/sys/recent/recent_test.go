package recent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// recentGLibSample is a recently-used.xbel as GLib 2.80 writes it, with
// an entry from another program that has a title, an icon and two
// applications, and a private entry.
const recentGLibSample = `<?xml version="1.0" encoding="UTF-8"?>
<xbel version="1.0"
      xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks"
      xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info"
>
  <bookmark href="file:///home/u/Documents/a%20b(1).txt" added="2024-03-01T10:00:00.123456Z" modified="2024-03-02T10:00:00.000001Z" visited="2024-03-02T10:00:00.000001Z">
    <title>A &amp; B</title>
    <info>
      <metadata owner="http://freedesktop.org">
        <mime:mime-type type="text/plain"/>
        <bookmark:icon href="file:///icon.png" type="image/png"/>
        <bookmark:groups>
          <bookmark:group>gedit</bookmark:group>
        </bookmark:groups>
        <bookmark:applications>
          <bookmark:application name="gedit" exec="&apos;gedit %u&apos;" modified="2024-03-02T10:00:00.000001Z" count="3"/>
          <bookmark:application name="old" exec="&apos;old %u&apos;" timestamp="1700000000" count="1"/>
        </bookmark:applications>
      </metadata>
    </info>
  </bookmark>
  <bookmark href="file:///home/u/secret.pdf" added="2024-04-01T00:00:00Z" modified="2024-04-01T00:00:00Z" visited="2024-04-01T00:00:00Z">
    <info>
      <metadata owner="http://freedesktop.org">
        <mime:mime-type type="application/pdf"/>
        <bookmark:applications>
          <bookmark:application name="evince" exec="&apos;evince %u&apos;" modified="2024-04-01T00:00:00Z" count="1"/>
        </bookmark:applications>
        <bookmark:private/>
      </metadata>
    </info>
  </bookmark>
</xbel>`

// recentTemp returns an XBEL in a new temporary folder and that folder.
func recentTemp(t *testing.T) (*XBEL, string) {
	t.Helper()
	dir := t.TempDir()
	return &XBEL{Path: filepath.Join(dir, "sub", "recently-used.xbel")}, dir
}

// recentFile creates a file in dir and returns its path.
func recentFile(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// recentClock makes updates record times one second apart.
func recentClock(t *testing.T) {
	t.Helper()
	old := nowUTC
	tm := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	nowUTC = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		tm = tm.Add(time.Second)
		return tm
	}
	t.Cleanup(func() { nowUTC = old })
}

func TestRecentParseGLib(t *testing.T) {
	x, _ := recentTemp(t)
	os.MkdirAll(filepath.Dir(x.Path), 0o700)
	if err := os.WriteFile(x.Path, []byte(recentGLibSample), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := x.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items", len(items))
	}
	s, a := items[0], items[1] // newest first
	if s.URI != "file:///home/u/secret.pdf" || !s.Private || s.MIMEType != "application/pdf" {
		t.Errorf("private item = %+v", s)
	}
	if runtime.GOOS != "windows" && a.Path != "/home/u/Documents/a b(1).txt" {
		t.Errorf("Path = %q", a.Path)
	}
	if a.Title != "A & B" || a.MIMEType != "text/plain" || len(a.Groups) != 1 || a.Groups[0] != "gedit" {
		t.Errorf("item = %+v", a)
	}
	if want := time.Date(2024, 3, 1, 10, 0, 0, 123456000, time.UTC); !a.Added.Equal(want) {
		t.Errorf("Added = %v, want %v", a.Added, want)
	}
	if len(a.Apps) != 2 || a.Apps[0] != (App{"gedit", "'gedit %u'", 3, time.Date(2024, 3, 2, 10, 0, 0, 1000, time.UTC)}) ||
		!a.Apps[1].Modified.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("Apps = %+v", a.Apps)
	}
}

func TestRecentRoundTrip(t *testing.T) {
	bs, err := parseXBEL([]byte(recentGLibSample))
	if err != nil {
		t.Fatal(err)
	}
	out := encodeXBEL(bs)
	bs2, err := parseXBEL(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if fmt.Sprintf("%+v", recentDeref(bs)) != fmt.Sprintf("%+v", recentDeref(bs2)) {
		t.Errorf("round trip changed entries:\n%+v\n%+v", recentDeref(bs), recentDeref(bs2))
	}
	for _, want := range []string{`<bookmark:icon href="file:///icon.png" type="image/png"/>`, `<title>A &amp; B</title>`, `exec="&#39;gedit %u&#39;"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %s:\n%s", want, out)
		}
	}
}

func recentDeref(bs []*bookmark) []bookmark {
	var out []bookmark
	for _, b := range bs {
		out = append(out, *b)
	}
	return out
}

func TestRecentAdd(t *testing.T) {
	recentClock(t)
	x, dir := recentTemp(t)
	ctx := context.Background()
	f := recentFile(t, dir, "my notes.md")
	if err := x.Add(ctx, f, &Options{AppName: "notes", Groups: []string{"Office"}}); err != nil {
		t.Fatal(err)
	}
	if err := x.Add(ctx, f, &Options{AppName: "notes", Private: true}); err != nil {
		t.Fatal(err)
	}
	if err := x.Add(ctx, f, &Options{AppName: "other", AppExec: "other --open %f", MIMEType: "text/markdown"}); err != nil {
		t.Fatal(err)
	}
	items, err := x.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	it := items[0]
	if it.Path != f || it.URI != fileURI(f, winPaths) || !strings.Contains(it.URI, "my%20notes.md") {
		t.Errorf("Path %q URI %q", it.Path, it.URI)
	}
	if it.MIMEType != "text/markdown" || !it.Private || len(it.Groups) != 1 {
		t.Errorf("item = %+v", it)
	}
	if !it.Added.Before(it.Modified) || !it.Modified.Equal(it.Visited) {
		t.Errorf("times %v %v %v", it.Added, it.Modified, it.Visited)
	}
	if len(it.Apps) != 2 || it.Apps[0].Name != "notes" || it.Apps[0].Count != 2 || it.Apps[0].Exec != "'notes %u'" ||
		it.Apps[1].Exec != "other --open %f" || it.Apps[1].Count != 1 {
		t.Errorf("Apps = %+v", it.Apps)
	}
	fi, err := os.Stat(x.Path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := x.Add(ctx, filepath.Join(dir, "missing"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestRecentAddKeepsOthers(t *testing.T) {
	x, dir := recentTemp(t)
	os.MkdirAll(filepath.Dir(x.Path), 0o700)
	os.WriteFile(x.Path, []byte(recentGLibSample), 0o600)
	f := recentFile(t, dir, "new.txt")
	ctx := context.Background()
	if err := x.Add(ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	items, err := x.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Path != f || items[0].MIMEType != "text/plain" || items[0].Apps[0].Name != defaultAppName() {
		t.Fatalf("items = %+v", items)
	}
	if items[2].Title != "A & B" || len(items[2].Apps) != 2 {
		t.Errorf("other entry changed: %+v", items[2])
	}
}

func TestRecentAddMatchesGLibURI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	x, dir := recentTemp(t)
	f := recentFile(t, dir, "a b(1).txt")
	// An entry another program wrote with every byte escaped.
	var esc strings.Builder
	for _, c := range []byte(f) {
		if c == '/' {
			esc.WriteByte(c)
		} else {
			fmt.Fprintf(&esc, "%%%02x", c)
		}
	}
	doc := strings.Replace(recentGLibSample, "file:///home/u/Documents/a%20b(1).txt", "file://"+esc.String(), 1)
	os.MkdirAll(filepath.Dir(x.Path), 0o700)
	os.WriteFile(x.Path, []byte(doc), 0o600)
	if err := x.Add(context.Background(), f, &Options{AppName: "gedit"}); err != nil {
		t.Fatal(err)
	}
	items, _ := x.List(context.Background())
	if len(items) != 2 || items[0].Apps[0].Count != 4 {
		t.Errorf("items = %+v", items)
	}
}

func TestRecentRemove(t *testing.T) {
	x, dir := recentTemp(t)
	ctx := context.Background()
	a, b := recentFile(t, dir, "a"), recentFile(t, dir, "b")
	x.Add(ctx, a, nil)
	x.Add(ctx, b, nil)
	os.Remove(a)
	if err := x.Remove(ctx, a); err != nil {
		t.Fatal(err)
	}
	items, _ := x.List(ctx)
	if len(items) != 1 || items[0].Path != b {
		t.Errorf("items = %+v", items)
	}
	fi1, _ := os.Stat(x.Path)
	if err := x.Remove(ctx, a); err != nil { // nothing to remove: no write
		t.Fatal(err)
	}
	fi2, _ := os.Stat(x.Path)
	if !os.SameFile(fi1, fi2) {
		t.Error("file rewritten though nothing was removed")
	}
}

func TestRecentMaxItems(t *testing.T) {
	recentClock(t)
	x, dir := recentTemp(t)
	x.MaxItems = 3
	ctx := context.Background()
	var files []string
	for i := range 5 {
		files = append(files, recentFile(t, dir, fmt.Sprint(i)))
		if err := x.Add(ctx, files[i], nil); err != nil {
			t.Fatal(err)
		}
	}
	x.Add(ctx, files[2], nil) // used again: newest
	items, _ := x.List(ctx)
	var got []string
	for _, it := range items {
		got = append(got, filepath.Base(it.Path))
	}
	if strings.Join(got, ",") != "2,4,3" {
		t.Errorf("kept %v", got)
	}
}

func TestRecentLimitsAndDamage(t *testing.T) {
	x, dir := recentTemp(t)
	ctx := context.Background()
	os.MkdirAll(filepath.Dir(x.Path), 0o700)
	os.WriteFile(x.Path, []byte(recentGLibSample), 0o600)
	x.MaxFileSize = 100
	if _, err := x.List(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("List over limit: %v", err)
	}
	if err := x.Add(ctx, recentFile(t, dir, "f"), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Add over limit: %v", err)
	}
	x.MaxFileSize = 0
	bad := []byte("<xbel><bookmark href='x'>")
	os.WriteFile(x.Path, bad, 0o600)
	if err := x.Add(ctx, recentFile(t, dir, "g"), nil); err == nil {
		t.Error("Add on a damaged file worked")
	}
	if got, _ := os.ReadFile(x.Path); string(got) != string(bad) {
		t.Error("damaged file was overwritten")
	}
	for _, doc := range []string{"<html/>", "no xml", "<xbel>" + strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100) + "</xbel>"} {
		if _, err := parseXBEL([]byte(doc)); err == nil {
			t.Errorf("parse %.20q: no error", doc)
		}
	}
	os.WriteFile(x.Path, nil, 0o600)
	if items, err := x.List(ctx); err != nil || len(items) != 0 {
		t.Errorf("empty file: %v %v", items, err)
	}
}

func TestRecentContext(t *testing.T) {
	x, dir := recentTemp(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := recentFile(t, dir, "f")
	if err := x.Add(ctx, f, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Add: %v", err)
	}
	if _, err := x.List(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("List: %v", err)
	}
	if _, err := os.Stat(x.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Error("file written with a done context")
	}
}

func TestRecentConcurrent(t *testing.T) {
	x, dir := recentTemp(t)
	ctx := context.Background()
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		f := recentFile(t, dir, fmt.Sprint("f", i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A second XBEL value for the same file, as another
			// process would have.
			if err := (&XBEL{Path: x.Path}).Add(ctx, f, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	items, err := x.List(ctx)
	if err != nil || len(items) != n {
		t.Errorf("got %d items, %v", len(items), err)
	}
}

func TestRecentURI(t *testing.T) {
	for p, want := range map[string]string{
		"/a b/c(1)!.txt":  "file:///a%20b/c(1)!.txt",
		"/x/%#?é":         "file:///x/%25%23%3F%C3%A9",
		"/~u/a+b,c;d=e@f": "file:///~u/a+b,c%3Bd=e@f",
	} {
		if got := fileURI(p, false); got != want {
			t.Errorf("fileURI(%q) = %q, want %q", p, got, want)
		}
		if got := uriPath(want, false); got != p {
			t.Errorf("uriPath(%q) = %q", want, got)
		}
	}
	for p, want := range map[string]string{
		`C:\x`:               "file:///C:/x",
		`C:\a b\é`:           "file:///C:/a%20b/%C3%A9",
		`\\server\share\a b`: "file://server/share/a%20b",
		`\\se rv'er\share\x`: "file://se%20rv'er/share/x",
	} {
		if got := fileURI(p, true); got != want {
			t.Errorf("fileURI(%q, true) = %q, want %q", p, got, want)
		}
		if got := uriPath(want, true); got != p {
			t.Errorf("uriPath(%q, true) = %q, want %q", want, got, p)
		}
	}
	for _, u := range []string{"https://x/y", "file://host/y", "file:///a%00b", "file:///a%zz", "file:/x", "file://", "file:///a?b"} {
		if got := uriPath(u, false); got != "" {
			t.Errorf("uriPath(%q) = %q, want \"\"", u, got)
		}
	}
	for _, u := range []string{"file://h%2Fx/y", "file://h%00/y", "file://%zz/y"} {
		if got := uriPath(u, true); got != "" {
			t.Errorf("uriPath(%q, true) = %q, want \"\"", u, got)
		}
	}
	if got := uriPath("FILE://localhost/a%20b", false); got != "/a b" {
		t.Errorf("localhost: %q", got)
	}
	if got := uriPath("file://LOCALHOST/C:/a", true); got != `C:\a` {
		t.Errorf("localhost, win: %q", got)
	}
}

// TestRecentParseMetadata checks that only the freedesktop.org metadata
// counts, and that the first of duplicate entries and applications wins.
func TestRecentParseMetadata(t *testing.T) {
	doc := `<?xml version="1.0"?>
<xbel xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks"
      xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info">
  <bookmark href="file:///a">
    <info>
      <metadata owner="x">
        <mime:mime-type type="bad/x"/>
        <bookmark:applications>
          <bookmark:application name="evil" exec="e" count="1"/>
        </bookmark:applications>
      </metadata>
    </info>
    <info>
      <metadata owner="http://freedesktop.org">
        <mime:mime-type type="text/plain"/>
        <bookmark:applications>
          <bookmark:application name="good" exec="g" count="2"/>
          <bookmark:application name="good" exec="g2" count="9"/>
        </bookmark:applications>
      </metadata>
      <other>
        <mime:mime-type type="bad/y"/>
        <bookmark:applications>
          <bookmark:application name="evil2" exec="e" count="1"/>
        </bookmark:applications>
      </other>
    </info>
  </bookmark>
  <bookmark href="file:///a">
    <title>second</title>
  </bookmark>
</xbel>`
	bs, err := parseXBEL([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 {
		t.Fatalf("got %d entries, want 1", len(bs))
	}
	b := bs[0]
	if b.title != "" {
		t.Errorf("title %q: the second entry with the href won", b.title)
	}
	if b.mime != "text/plain" {
		t.Errorf("mime %q, want text/plain", b.mime)
	}
	if len(b.apps) != 1 || b.apps[0].Name != "good" || b.apps[0].Exec != "g" || b.apps[0].Count != 2 {
		t.Errorf("apps %+v, want only the first good", b.apps)
	}
}

// TestRecentDesktop uses the desktop's list, which TestMain moved into a
// temporary folder.
func TestRecentDesktop(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		t.Skip("would change the real recent-files list")
	}
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	if want := filepath.Join(data, "recently-used.xbel"); DefaultXBELPath() != want {
		t.Fatalf("DefaultXBELPath() = %q, want %q", DefaultXBELPath(), want)
	}
	ctx := context.Background()
	f := recentFile(t, t.TempDir(), "doc.pdf")
	if err := Add(ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	items, err := List(ctx)
	if err != nil || len(items) != 1 || items[0].Path != f || items[0].MIMEType != "application/pdf" {
		t.Errorf("List = %+v, %v", items, err)
	}
}

// Without the desktop's type database a text file with a known extension has
// that extension's type.
func TestRecentGuessWithoutDatabase(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		t.Skip("these systems have no such database")
	}
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv("XDG_DATA_HOME", none)
	t.Setenv("XDG_DATA_DIRS", none)
	dir := t.TempDir()
	for name, want := range map[string]string{
		"page.html": "text/html", "doc.pdf": "application/pdf", "notes": "text/plain",
	} {
		if got := guessMIME(recentFile(t, dir, name)); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func FuzzRecentXBEL(f *testing.F) {
	f.Add([]byte(recentGLibSample))
	f.Add([]byte(`<xbel><bookmark href="a"><title>t</title><info><metadata owner="http://freedesktop.org"/></info></bookmark></xbel>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		bs, err := parseXBEL(data)
		if err != nil {
			return
		}
		out := encodeXBEL(bs)
		bs2, err := parseXBEL(out)
		if err != nil {
			t.Fatalf("own output does not parse: %v\n%s", err, out)
		}
		if len(bs2) != len(bs) {
			t.Fatalf("%d entries became %d\n%s", len(bs), len(bs2), out)
		}
		if out2 := encodeXBEL(bs2); string(out2) != string(out) {
			t.Fatalf("second round trip differs:\n%s\n%s", out, out2)
		}
	})
}

// GTK records the type it tells from the file, not from the extension
// alone: an empty file is application/x-zerosize, and text without an
// extension is text. A type that said little is replaced on the next use.
func TestRecentAddGuessesAsGTK(t *testing.T) {
	dir := t.TempDir()
	x := &XBEL{Path: filepath.Join(dir, "list.xbel")}
	f := filepath.Join(dir, "notes")
	ctx := context.Background()
	for _, c := range []struct{ content, want string }{
		{"", "application/x-zerosize"},
		{"some text\n", "text/plain"},
		{"", "text/plain"}, // a telling type is kept
	} {
		if err := os.WriteFile(f, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := x.Add(ctx, f, nil); err != nil {
			t.Fatal(err)
		}
		items, err := x.List(ctx)
		if err != nil || len(items) != 1 {
			t.Fatalf("List = %v, %v", items, err)
		}
		if items[0].MIMEType != c.want {
			t.Errorf("content %q: MIME type %q, want %q", c.content, items[0].MIMEType, c.want)
		}
	}
}
