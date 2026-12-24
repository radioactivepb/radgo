package filesync

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// spellings calls fn, which renames or removes the file at path, with each
// spelling of accents until one is found. See respelled.
func spellings(path string, fn func(path string) error) error {
	dir, name := filepath.Split(path)
	err := fn(path)
	for _, form := range []norm.Form{norm.NFC, norm.NFD} {
		if errors.Is(err, fs.ErrNotExist) {
			err = fn(dir + form.String(name))
		}
	}
	return err
}

// clearFolder removes what is in a folder, which os.RemoveAll cannot always do
// where macOS is particular about the spelling.
func clearFolder(dir string) {
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if e.IsDir() {
			clearFolder(filepath.Join(dir, e.Name()))
		}
		spellings(filepath.Join(dir, e.Name()), os.Remove)
	}
}

// TestAccents: on some drives, macOS lists names with their accents apart (é
// as two characters), and is particular about the spelling that a file is
// renamed by. What is changed on one side has to get to the other one all the
// same.
func TestAccents(t *testing.T) {
	for _, name := range []string{"é", "Größe.txt", "a é b.txt", "が.txt", "한글.txt", "plain.txt", "für/x", "für/ü"} {
		for _, keep := range []time.Duration{0, -1} {
			for _, side := range []Side{A, B} {
				p := newPair(t, &Options{KeepOld: keep, MaxDeletes: -1})
				t.Cleanup(func() { clearFolder(p.a.dir); clearFolder(p.b.dir) })
				on, off := p.a, p.b
				if side == B {
					on, off = off, on
				}
				// step syncs, and checks that both sides have only the file
				// other and this one, if path is not empty.
				step := func(what, path, data string) {
					t.Helper()
					r, err := p.s.Sync(ctx)
					if err != nil {
						t.Errorf("%s, KeepOld %v, on %v: %s: %v, %v", name, keep, side, what, r.Done, err)
						return
					}
					want := map[string]string{"other": "1"}
					if path != "" {
						want[path] = data
					}
					for i, d := range []realDisk{p.a, p.b} {
						got := map[string]string{}
						for q, c := range d.files(false) {
							if q[len(q)-1] != '/' {
								got[norm.NFC.String(q)] = c
							}
						}
						if !maps.Equal(got, want) {
							t.Errorf("%s, KeepOld %v, on %v: %s: %v has\n%swant\n%s", name, keep, side, what, Side(i), show(got), show(want))
						}
					}
				}
				move := func(from, to string) {
					t.Helper()
					if err := spellings(on.p(from), func(path string) error { return os.Rename(path, on.p(to)) }); err != nil {
						t.Fatal(err)
					}
				}
				p.write(on, "other=1", name+"=first")
				step("new", name, "first")
				p.write(on, name+"=second, longer")
				step("edited", name, "second, longer")
				p.write(off, name+"=third")
				step("edited on the other side", name, "third")
				move(name, "moved")
				step("moved", "moved", "third")
				move("moved", name)
				step("moved back", name, "third")
				mark := on.marks()[0]
				text, err := os.ReadFile(on.p(mark))
				if err != nil {
					t.Fatal(err)
				}
				clearFolder(on.dir)
				p.write(on, "other=1", mark+"="+string(text))
				step("all deleted", "", "")
				if list := off.files(false); len(list) != 1 {
					t.Errorf("%s, KeepOld %v, on %v: left on the other side:\n%s", name, keep, side, show(list))
				}
			}
		}
	}
}
