package filesync

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestEveryCombination goes through all that can have happened to one path
// on the two sides since the last sync.
func TestEveryCombination(t *testing.T) {
	put := func(p *memPair, d *memDisk, what string) {
		if what == "same" {
			return
		}
		d.removeAll("p")
		switch what {
		case "":
		case "folder", "folder/f", "folder/g":
			if err := d.mkdir("p"); err != nil {
				t.Fatal(err)
			}
			if _, f, ok := strings.Cut(what, "/"); ok {
				p.save(d, "p/"+f, what+d.name)
			}
		default:
			p.save(d, "p", what)
		}
	}
	states := []string{"same", "", "one", "two", "folder", "folder/f", "folder/g"}
	n := 0
	for _, base := range []string{"", "old", "folder", "folder/f"} {
		for _, a := range states {
			for _, b := range states {
				n++
				p := newMemPair(t, 1)
				put(p, p.a, base)
				p.sync()
				p.now = p.now.Add(time.Hour)
				was := p.a.files(false)
				put(p, p.a, a)
				put(p, p.b, b)
				fa, fb := p.a.files(false), p.b.files(false)
				p.now = p.now.Add(time.Hour)
				plan, err := p.s.Plan(ctx)
				if err != nil {
					t.Fatal(err)
				}
				plan.AllowDeletes = true
				if _, err := p.s.Apply(ctx, plan); err != nil {
					t.Fatalf("%q: %q, %q: Apply: %v", base, a, b, err)
				}
				got := p.a.files(false)
				if gb := p.b.files(false); !maps.Equal(got, gb) {
					t.Fatalf("%q: %q, %q: A:\n%sB:\n%s", base, a, b, show(got), show(gb))
				}
				if want, ok := expected(was, fa, fb, p.now); ok && !maps.Equal(onlyFiles(got), want) {
					t.Errorf("%q: %q, %q: got\n%swant\n%s", base, a, b, show(got), show(want))
				}
				// What a side has made since is there still.
				for _, side := range []map[string]string{fa, fb} {
					for q, c := range side {
						if c == "" || was[q] == c {
							continue
						}
						found := false
						for _, have := range got {
							found = found || have == c
						}
						if !found {
							t.Errorf("%q: %q, %q: %q is lost:\n%s", base, a, b, c, show(got))
						}
					}
				}
				if plan, err := p.s.Plan(ctx); err != nil || !plan.Empty() {
					t.Errorf("%q: %q, %q: then %+v, %v", base, a, b, plan, err)
				}
				p.s.Close()
			}
		}
	}
	if n != 4*7*7 {
		t.Errorf("%d combinations", n)
	}
}

// TestSpelling changes only the spelling of names, on real folders. Whether
// their file system ignores case or the form of accents does not matter.
func TestSpelling(t *testing.T) {
	const composed, decomposed = "caf\u00e9", "cafe\u0301"
	p := newPair(t, nil)
	p.write(p.a, "readme=1", composed+"=2", "Dir/x=3")
	p.sync()
	for _, r := range [][2]string{{"readme", "README"}, {composed, decomposed}, {"Dir", "dir"}} {
		if err := os.Rename(p.a.p(r[0]), p.a.p(r[1])); err != nil {
			t.Skip(err) // not every driver can
		}
	}
	want := p.a.files(false)
	for range 2 {
		p.sync()
		if a, b := p.a.files(false), p.b.files(false); !maps.Equal(a, want) || !maps.Equal(b, want) {
			t.Fatalf("A:\n%sB:\n%swant\n%s", show(a), show(b), show(want))
		}
	}
	if a := p.actions(); len(a) != 0 {
		t.Errorf("then: %v", a)
	}
}

// TestLongNames: a conflict copy of a file with the longest possible name,
// deep down.
func TestLongNames(t *testing.T) {
	p := newPair(t, nil)
	deep := strings.Repeat("folder with a name/", 20)
	name := strings.Repeat("é", 125) + ".txt" // 254 bytes
	if err := os.MkdirAll(p.a.p(deep), 0o755); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(p.a.p(deep+name), []byte("a"), 0o644); err != nil {
		t.Skip(err)
	}
	// HFS+ takes the accents apart, which makes the name longer.
	list := matches(t, p.a.p(deep), "*.txt")
	if len(list) != 1 {
		t.Fatal(list)
	}
	// On exFAT, macOS lists the name taken apart, but does not remove the file
	// by that name if it is as long as this.
	short := name
	t.Cleanup(func() {
		os.Remove(p.a.p(deep + short))
		os.Remove(p.b.p(deep + short))
	})
	name = filepath.Base(list[0])
	if _, err := os.Lstat(p.a.p(deep + name)); err != nil {
		t.Skip(err)
	}
	if err := os.MkdirAll(p.b.p(deep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.b.p(deep+name), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.sync()
	c := conflictName(deep+name, time.Now(), 1)
	if len(c)-len(deep) > maxName {
		t.Errorf("%d bytes", len(c)-len(deep))
	}
	p.wantBoth(deep+name+"=a", c+"=b")
}

// TestMoveChecked is about the systems that cannot refuse to replace.
func TestMoveChecked(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "y=2", "d/z=3")
	l, err := p.folder(p.a).open()
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	move := func(a, b string) error {
		return l.(*local).two(a, b, moveChecked)
	}
	for _, c := range [][2]string{{"x", "y"}, {"x", "d"}, {"d", "x"}} {
		if err := move(c[0], c[1]); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if err := move("none", "n"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("none: %v", err)
	}
	p.want(p.a, "x=1", "y=2", "d/z=3")
	for _, c := range [][2]string{{"x", "d/x"}, {"d", "e"}} {
		if err := move(c[0], c[1]); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
	p.want(p.a, "y=2", "e/x=1", "e/z=3")
}

// bytesSource makes the choices of a world from the bytes of a fuzz input.
type bytesSource struct{ b []byte }

func (s *bytesSource) Seed(int64) {}
func (s *bytesSource) Int63() int64 {
	var x [8]byte
	n := copy(x[:2], s.b)
	s.b = s.b[n:]
	return int64(uint64(binary.LittleEndian.Uint16(x[:])) * 0x9e3779b97f4a7c15 >> 1)
}

// FuzzSync has a user and a sync do what the input says.
func FuzzSync(f *testing.F) {
	for i := range 8 {
		b := make([]byte, 600)
		rand.New(rand.NewSource(int64(i))).Read(b)
		f.Add(b, i%2 == 0)
	}
	f.Fuzz(func(t *testing.T, data []byte, fold bool) {
		if len(data) > 4096 {
			return
		}
		w := newWorld(t, 1)
		src := &bytesSource{data}
		w.r = rand.New(src)
		if fold {
			w.names = []string{"a", "A", "b", "B", "c"}
			w.mem[B].fold = true
		}
		for len(src.b) > 0 {
			for range 1 + w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			w.hook = func(side Side, op string, paths ...string) error {
				w.meddle(side, op, paths)
				return nil
			}
			w.sync()
			w.settle()
			w.checkFold()
		}
	})
}

func FuzzConflictName(f *testing.F) {
	f.Add("a/b.txt", 1)
	f.Add(strings.Repeat("ä", 200)+".tar.gz", 12)
	f.Add(".profile", 2)
	f.Fuzz(func(t *testing.T, p string, n int) {
		name := p[strings.LastIndexByte(p, '/')+1:]
		if n < 1 || name == "" || len(name) > maxName || !fs.ValidPath(p) {
			return
		}
		c := conflictName(p, time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), n)
		got := c[strings.LastIndexByte(c, '/')+1:]
		if dirOf(c) != dirOf(p) || got == name || len(got) > maxName || !strings.Contains(got, "2026-12-22") {
			t.Errorf("conflictName(%q, %d) = %q", p, n, c)
		}
		if utf8.ValidString(p) && !utf8.ValidString(c) {
			t.Errorf("conflictName(%q, %d) = %q is not UTF-8", p, n, c)
		}
		if windowsName(name) == nil && windowsName(got) != nil {
			t.Errorf("conflictName(%q, %d) = %q cannot be on Windows", p, n, c)
		}
	})
}

// TestOnlyBelowTemp: a sync makes nothing outside the two folders but its
// state file.
func TestOnlyBelowTemp(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1")
	p.sync()
	var names []string
	for _, path := range matches(t, p.dir, "*") {
		names = append(names, filepath.Base(path))
	}
	if fmt.Sprint(names) != "[a b state]" {
		t.Errorf("%v in %s", names, filepath.Base(p.dir))
	}
}
