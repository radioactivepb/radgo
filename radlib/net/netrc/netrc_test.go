package netrc

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const sample = `# comment
machine example.com login first password one
machine EXAMPLE.com login second password two
machine q.test login "a b" password "p\"w\n" account acct
default login anon password guest
`

func TestFind(t *testing.T) {
	cases := []struct {
		data string
		host string
		want Entry
		ok   bool
	}{
		{sample, "example.com", Entry{"first", "one", ""}, true},
		{sample, "Example.COM", Entry{"first", "one", ""}, true},
		{sample, "q.test", Entry{"a b", "p\"w\n", "acct"}, true},
		{sample, "other", Entry{"anon", "guest", ""}, true},
		// an empty quoted password must not swallow the next keyword
		{`machine a login x password "" machine b login y password z`, "b", Entry{"y", "z", ""}, true},
		{`machine a login x password ""`, "a", Entry{"x", "", ""}, true},
		{"machine a login x", "b", Entry{}, false},
		// a default before the machine applies to it, as in curl
		{"default login d\nmachine a login x", "a", Entry{"d", "", ""}, true},
		// the entry ends at the next machine: its tokens do not leak in
		{"machine a login x\nmachine b password p", "a", Entry{"x", "", ""}, true},
		// tokens before any machine are ignored
		{"login stray password s\nmachine a login x", "a", Entry{"x", "", ""}, true},
		// a comment only starts a token
		{"machine a login x#y password p # note\n", "a", Entry{"x#y", "p", ""}, true},
		// an unterminated quote is a broken file
		{`machine a login "x y`, "a", Entry{}, false},
		{"machine a\tlogin\r\nx", "a", Entry{"x", "", ""}, true},
		// keyword at the end of the input
		{"machine a login", "a", Entry{}, false},
		{"", "a", Entry{}, false},
	}
	for _, c := range cases {
		got, ok, err := Find([]byte(c.data), c.host)
		if err != nil && (c.ok || !errors.Is(err, ErrSyntax)) || got != c.want || ok != c.ok {
			t.Errorf("Find(%q, %q) = %+v %v, want %+v %v", c.data, c.host, got, ok, c.want, c.ok)
		}
	}
}

func TestMacdef(t *testing.T) {
	data := "machine a login x\nmacdef init\nlogin evil\npassword evil\nmachine b login evil\n\nmachine b login y password z\n"
	if got, ok, err := Find([]byte(data), "a"); err != nil || !ok || got != (Entry{Login: "x"}) {
		t.Errorf("a = %+v %v", got, ok)
	}
	if got, ok, err := Find([]byte(data), "b"); err != nil || !ok || got != (Entry{Login: "y", Password: "z"}) {
		t.Errorf("b = %+v %v", got, ok)
	}
	// CRLF line ends and a macro that runs to the end of the file
	data = "macdef m\r\ncd /\r\n\r\nmachine c login w\r\nmacdef n\r\nmachine c login evil"
	if got, ok, err := Find([]byte(data), "c"); err != nil || !ok || got.Login != "w" {
		t.Errorf("c = %+v %v", got, ok)
	}
}

func TestLookupFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "netrc")
	if err := os.WriteFile(p, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, err := Lookup("example.com", &Options{Path: p})
	if err != nil || !ok || e.Login != "first" {
		t.Fatalf("Lookup = %+v %v %v", e, ok, err)
	}
	missing := filepath.Join(dir, "missing")
	if _, ok, err := Lookup("x", &Options{Path: missing}); ok || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing named file: ok=%v err=%v", ok, err)
	}
	t.Setenv("NETRC", missing)
	if _, ok, err := Lookup("x", nil); ok || err != nil {
		t.Fatalf("missing default file: ok=%v err=%v", ok, err)
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Lookup("x", &Options{Path: big, MaxSize: 99}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big file: err=%v", err)
	}
	if _, _, err := Lookup("x", &Options{Path: big, MaxSize: 100}); err != nil {
		t.Fatalf("file at the limit: err=%v", err)
	}
	if _, _, err := Lookup("x", &Options{Path: big, MaxSize: -1}); err != nil {
		t.Fatalf("no limit: err=%v", err)
	}
	if _, _, err := Lookup("x", &Options{Path: dir}); err == nil {
		t.Fatal("reading a directory did not fail")
	}
}

func TestLookupDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows
	t.Setenv("home", home)        // Plan 9
	t.Setenv("NETRC", "")
	if _, ok, err := Lookup("a", nil); ok || err != nil {
		t.Fatalf("no file: ok=%v err=%v", ok, err)
	}
	if err := os.WriteFile(filepath.Join(home, "_netrc"), []byte("machine a login under"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, _ := Lookup("a", nil)
	if runtime.GOOS == "windows" {
		if e.Login != "under" {
			t.Errorf("_netrc on Windows: %+v", e)
		}
	} else if ok {
		t.Errorf("_netrc read on %s: %+v", runtime.GOOS, e)
	}
	if err := os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine a login dot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, _, _ := Lookup("a", nil); e.Login != "dot" {
		t.Errorf(".netrc: %+v", e)
	}
	env := filepath.Join(home, "env")
	if err := os.WriteFile(env, []byte("machine a login env"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NETRC", env)
	if e, _, _ := Lookup("a", nil); e.Login != "env" {
		t.Errorf("$NETRC: %+v", e)
	}
}

func TestFindEmptyHost(t *testing.T) {
	data := []byte("machine \"\" login empty\nmachine a login a\ndefault login def\n")
	if e, ok, err := Find(data, ""); err != nil || !ok || e.Login != "def" {
		t.Errorf("empty host = %+v, %v; want the default entry", e, ok)
	}
	if _, ok, err := Find([]byte("machine"), ""); err != nil || ok {
		t.Error("bare machine matched an empty host")
	}
}

func FuzzFind(f *testing.F) {
	f.Add([]byte(sample), "example.com")
	f.Add([]byte(`"unterminated \`), "x")
	f.Add([]byte("macdef x\nlogin y\n\nmachine x login z"), "x")
	f.Fuzz(func(t *testing.T, data []byte, host string) {
		Find(data, host)
	})
}

// No value of one entry comes from another, whatever is wrong with the first.
func TestFindKeepsEntriesApart(t *testing.T) {
	const b = "machine b login bob password hunter2 account dept\n"
	for _, c := range []struct {
		data string
		want Entry // for host a; b always gets its own
	}{
		{"machine a login alice password #s3cret\n" + b, Entry{"alice", "#s3cret", ""}},
		{"machine a login #alice password x\n" + b, Entry{"#alice", "x", ""}},
		{"machine a login alice password x account #1\n" + b, Entry{"alice", "x", "#1"}},
		{"machine a login alice password \"#s3cret\" # note\n" + b, Entry{"alice", "#s3cret", ""}},
		// a value may be on a later line, after comments
		{"machine a login alice password\n# note\n s3cret\n" + b, Entry{"alice", "s3cret", ""}},
		{"machine a login alice #password old\n password new\n" + b, Entry{"alice", "new", ""}},
		{"machine a login alice password machine\n" + b, Entry{"alice", "machine", ""}},
		{"machine a login alice password\n\"machine\"\n" + b, Entry{"alice", "machine", ""}},
		// a keyword without its value
		{"machine a login alice password\n" + b, Entry{"alice", "", ""}},
		{"machine a login alice password\r\n# note\r\n\r\n  " + b, Entry{"alice", "", ""}},
		{"machine a login\ndefault login guest password guest\n", Entry{}},
		{"machine a login alice password", Entry{"alice", "", ""}},
		{"machine a login alice password\nmacdef init\nlogin carol\n\n" + b, Entry{"alice", "", ""}},
		{"machine\n" + b + "machine a login alice\n", Entry{"alice", "", ""}},
	} {
		if got, ok, err := Find([]byte(c.data), "a"); err != nil || !ok || got != c.want {
			t.Errorf("Find(%q, a) = %+v %v, want %+v", c.data, got, ok, c.want)
		}
		if got, ok, err := Find([]byte(c.data), "b"); strings.Contains(c.data, b) && (err != nil || !ok || got != Entry{"bob", "hunter2", "dept"}) {
			t.Errorf("Find(%q, b) = %+v %v", c.data, got, ok)
		}
	}
}

// A quoted token that does not end on its line could have taken in the next
// entry: nothing is given for any host, as curl refuses the file.
func TestFindRefusesMissingEndQuote(t *testing.T) {
	const b = "machine b login bob password hunter2 account dept\n"
	for _, data := range []string{
		"machine a login alice password \"s3cret\n" + b,
		"machine a login alice password \"s3 cret\r\n" + b,
		"machine a login alice password \"s3cret\\\n" + b,
		"machine a login \"alice\npassword s3cret\n" + b,
		"machine a login alice password\n\"s3cret\n" + b,
		"machine \"a\n" + b,
	} {
		for _, host := range []string{"a", "b"} {
			if got, ok, err := Find([]byte(data), host); ok || got != (Entry{}) || !errors.Is(err, ErrSyntax) {
				t.Errorf("Find(%q, %s) = %+v %v %v, want nothing and ErrSyntax", data, host, got, ok, err)
			}
		}
		path := filepath.Join(t.TempDir(), "netrc")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Lookup("b", &Options{Path: path}); !errors.Is(err, ErrSyntax) {
			t.Errorf("Lookup of %q: %v, want ErrSyntax", data, err)
		}
	}
}
