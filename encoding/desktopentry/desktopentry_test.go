package desktopentry

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

const sample = `# A comment
[Desktop Entry]
Type=Application
Name=Example
Name[de]=Beispiel
Name[de_AT]=Beispiel (AT)
Comment=Line one\nline two
Exec=example --title="a b" %U
Categories=Utility;Development;
Keywords=semi\;colon;two;
Actions=new;
# trailing comment

[Desktop Action new]
Name=New Window
Exec=example --new
`

func TestRoundTrip(t *testing.T) {
	f, err := ParseBytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(f.Bytes()); got != sample {
		t.Errorf("round trip:\n%s", got)
	}
	g := f.Group("Desktop Entry")
	if v, _ := g.Get("Comment"); v != "Line one\nline two" {
		t.Errorf("comment %q", v)
	}
	if kw := g.Strings("Keywords"); !reflect.DeepEqual(kw, []string{"semi;colon", "two"}) {
		t.Errorf("keywords %q", kw)
	}
	for loc, want := range map[string]string{"de_AT.UTF-8": "Beispiel (AT)", "de_CH": "Beispiel", "de@euro": "Beispiel", "fr_FR": "Example", "": "Example"} {
		if got := g.Localized("Name", loc); got != want {
			t.Errorf("Localized(%q) = %q", loc, got)
		}
	}
	g.Set("Name", " leading space")
	g.SetStrings("Categories", []string{"Game"})
	g.Delete("Keywords")
	out := string(f.Bytes())
	if !strings.Contains(out, `Name=\sleading space`) || !strings.Contains(out, "Categories=Game;\n") || strings.Contains(out, "Keywords") {
		t.Errorf("edited:\n%s", out)
	}
	e := f.Entry()
	if e.Name != " leading space" || len(e.Actions) != 1 || e.Actions[0].Name != "New Window" {
		t.Errorf("entry %+v", e)
	}
}

func TestExec(t *testing.T) {
	for in, want := range map[string][]string{
		`example %U`:                          {"example", "%U"},
		`"/opt/my app/bin" --x "a \"q\" \$x"`: {"/opt/my app/bin", "--x", `a "q" $x`},
		`a  b`:                                {"a", "b"},
		`a ""`:                                {"a", ""},
	} {
		got, err := SplitExec(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("SplitExec(%q) = %q %v", in, got, err)
		}
		if back, _ := SplitExec(QuoteExec(want)); !reflect.DeepEqual(back, want) {
			t.Errorf("QuoteExec(%q) = %q", want, QuoteExec(want))
		}
	}
	for _, bad := range []string{`"unterminated`, `"bad \q escape"`} {
		if _, err := SplitExec(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	got, err := Expand(`app %F --name=%c %i --file=%f 100%%`, []string{"/a", "/b"}, "ico", "App", "/x.desktop")
	want := []string{"app", "/a", "/b", "--name=App", "--icon", "ico", "--file=/a", "100%"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Expand = %q %v", got, err)
	}
}

func TestValidate(t *testing.T) {
	v, err := exec.LookPath("desktop-file-validate")
	if err != nil {
		t.Skip("no desktop-file-validate")
	}
	e := Entry{
		Name: "Example", Comment: "Does things", Icon: "org.example.App",
		Exec:       QuoteExec([]string{"/opt/my app/example", "%U"}),
		Categories: []string{"Utility"}, MimeType: []string{"x-scheme-handler/example", "text/x-example"},
		Keywords: []string{"semi;colon"}, StartupNotify: true, StartupWMClass: "example",
		Actions: []Action{{ID: "new-window", Name: "New Window", Exec: "example --new"}},
		Extra:   map[string]string{"X-Example": "1"},
	}
	path := filepath.Join(t.TempDir(), "org.example.App.desktop")
	os.WriteFile(path, e.File().Bytes(), 0o644)
	if out, err := exec.Command(v, path).CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("desktop-file-validate: %v\n%s\n%s", err, out, e.File().Bytes())
	}
	back := e.File().Entry()
	back.Type = ""
	if !reflect.DeepEqual(*back, e) {
		t.Errorf("Entry round trip %+v", back)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(sample))
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := ParseBytes(b)
		if err != nil {
			return
		}
		again, err := ParseBytes(file.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if string(again.Bytes()) != string(file.Bytes()) {
			t.Fatal("not stable")
		}
	})
}

// TestEntryLinear checks that Entry is not quadratic in the number of
// keys or actions: a hostile 1 MB file used to take minutes (3707323:
// Get and Group were linear scans per key and per action). It checks
// the result at 40,000 keys and actions and that the time grows at most
// as n^1.6 from an eighth of that (testutil.CheckGrowth), not the time
// itself, so a slow or busy machine does not fail it.
func TestEntryLinear(t *testing.T) {
	hostile := func(n int) *File {
		var b strings.Builder
		b.WriteString("[Desktop Entry]\nActions=")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "a%d;a%d;", i, i)
		}
		b.WriteString("\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "K%d=v\n", i)
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "[Desktop Action a%d]\nName=x\n", i)
		}
		f, err := ParseBytes([]byte(b.String()))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	const n = 40000
	e := hostile(n).Entry()
	if len(e.Extra) != n || len(e.Actions) != n || e.Extra["K7"] != "v" || e.Actions[7].Name != "x" {
		t.Fatalf("got %d extra, %d actions", len(e.Extra), len(e.Actions))
	}
	testutil.CheckGrowth(t, n/8, n, 1.6, func(n int) func() {
		f := hostile(n)
		return func() { f.Entry() }
	})
}

// TestQuoteArgsPercent checks that literal arguments with percent signs
// survive Expand instead of being read as field codes.
func TestQuoteArgsPercent(t *testing.T) {
	lit := []string{"/opt/50%f off/app", "--url=http://x/a%20b", "%U", "100%"}
	exec := QuoteArgs(lit) + " %U"
	got, err := Expand(exec, []string{"/t1", "/t2"}, "", "", "")
	want := append(append([]string{}, lit...), "/t1", "/t2")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Expand(%q) = %q, %v; want %q", exec, got, err, want)
	}
	// And through a written file.
	e := Entry{Name: "x", Exec: exec}
	f, _ := ParseBytes(e.File().Bytes())
	if got, err := Expand(f.Entry().Exec, []string{"/t1", "/t2"}, "", "", ""); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("via file: %q, %v", got, err)
	}
}

// TestExpandDeprecated checks that an argument made only of deprecated
// field codes is removed, as the specification says, not left empty.
func TestExpandDeprecated(t *testing.T) {
	got, err := Expand(`app %d %D%n -x %m ""`, nil, "", "", "")
	want := []string{"app", "-x", ""}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Expand = %q, %v; want %q", got, err, want)
	}
}

func FuzzExec(f *testing.F) {
	f.Add(`app "a b" %F --x=%c 100%% "q \" \\ \$"`)
	f.Fuzz(func(t *testing.T, s string) {
		args, err := SplitExec(s)
		if err != nil {
			return
		}
		back, err := SplitExec(QuoteExec(args))
		if err != nil || !reflect.DeepEqual(back, args) && len(args) > 0 {
			t.Fatalf("QuoteExec(%q) = %q -> %q, %v", args, QuoteExec(args), back, err)
		}
		lit, err := Expand(QuoteArgs(args), []string{"/t"}, "i", "n", "/k")
		if err != nil || !reflect.DeepEqual(lit, args) && len(args) > 0 {
			t.Fatalf("QuoteArgs(%q) expands to %q, %v", args, lit, err)
		}
		Expand(s, []string{"/a", "-b"}, "i", "n", "/k")
	})
}

// scalesLinearly finds an n for which f(n) takes at least 50 ms, then
// compares it with f(8n): about 8 times as long for linear code, 64 for
// quadratic. Small and large runs alternate, each after a GC and the best
// of three, and it fails only if three attempts in a row exceed 24 times,
// so load that comes and goes does not fail it.
func scalesLinearly(t *testing.T, f func(n int)) {
	t.Helper()
	run := func(n int) time.Duration {
		runtime.GC()
		start := time.Now()
		f(n)
		return time.Since(start)
	}
	n := 1000
	for run(n) < 50*time.Millisecond && n < 1<<22 {
		n *= 2
	}
	var small, large time.Duration
	for attempt := 0; attempt < 3; attempt++ {
		small, large = time.Duration(1<<62), time.Duration(1<<62)
		for i := 0; i < 3; i++ {
			small = min(small, run(n))
			large = min(large, run(8*n))
		}
		if large <= 24*small {
			return
		}
	}
	t.Errorf("%d items took %v, %d took %v: not linear", n, small, 8*n, large)
}

// Entry.File went through Group.Set (a scan of the group) for each extra
// key and sorted them with an insertion sort.
func TestEntryFileManyExtraKeys(t *testing.T) {
	scalesLinearly(t, func(n int) {
		e := &Entry{Name: "x", Extra: map[string]string{}}
		for i := 0; i < n; i++ {
			e.Extra[fmt.Sprintf("X-Key-%06d", n-i)] = "v"
		}
		f := e.File()
		keys := f.Group("Desktop Entry").Keys()
		if len(keys) != n+3 || !sort.StringsAreSorted(keys[3:]) { // Type, Version, Name first
			t.Fatalf("%d keys, sorted=%v", len(keys), sort.StringsAreSorted(keys[3:]))
		}
	})
}

func TestEntryFileManyActions(t *testing.T) {
	scalesLinearly(t, func(n int) {
		e := &Entry{Name: "x"}
		for i := 0; i < n; i++ {
			e.Actions = append(e.Actions, Action{ID: fmt.Sprintf("a%d", i), Name: "n"})
		}
		e.Actions = append(e.Actions, Action{ID: "a0", Name: "again"})
		f := e.File()
		if len(f.Groups) != n+1 {
			t.Fatalf("%d groups", len(f.Groups))
		}
		if v, _ := f.Group("Desktop Action a0").Get("Name"); v != "again" {
			t.Fatalf("repeated ID: Name = %q", v)
		}
	})
}
