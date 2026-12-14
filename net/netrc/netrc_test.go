package netrc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const sample = `# comment
machine example.com login first password one
machine EXAMPLE.com login second password two
machine q.test login "a b" password "p\"w"
default login anon password guest
`

func TestFind(t *testing.T) {
	cases := []struct {
		host string
		want Entry
		ok   bool
	}{
		{"example.com", Entry{"first", "one"}, true},
		{"Example.COM", Entry{"first", "one"}, true},
		{"q.test", Entry{"a b", `p"w`}, true},
		{"other", Entry{"anon", "guest"}, true},
	}
	for _, c := range cases {
		got, ok := Find([]byte(sample), c.host)
		if got != c.want || ok != c.ok {
			t.Errorf("Find(%q) = %+v %v, want %+v %v", c.host, got, ok, c.want, c.ok)
		}
	}
	// an empty quoted password must not swallow the next keyword
	if got, ok := Find([]byte(`machine a login x password "" machine b login y password z`), "b"); !ok || got != (Entry{"y", "z"}) {
		t.Errorf("after empty password: %+v %v", got, ok)
	}
	if got, _ := Find([]byte(`machine a login x password ""`), "a"); got != (Entry{"x", ""}) {
		t.Errorf("empty password: %+v", got)
	}
	if _, ok := Find([]byte("machine a login x"), "b"); ok {
		t.Error("match without default")
	}
}

func TestLookupFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "netrc")
	if err := os.WriteFile(p, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, err := Lookup(p, "example.com")
	if err != nil || !ok || e.Login != "first" {
		t.Fatalf("Lookup = %+v %v %v", e, ok, err)
	}
	if _, ok, err := Lookup(filepath.Join(dir, "missing"), "x"); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, make([]byte, DefaultMaxSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Lookup(big, "x"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big file: err=%v", err)
	}
}

func FuzzFind(f *testing.F) {
	f.Add([]byte(sample), "example.com")
	f.Add([]byte(`"unterminated \`), "x")
	f.Fuzz(func(t *testing.T, data []byte, host string) {
		Find(data, host)
	})
}
