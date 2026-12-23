package filesync

import (
	"os"
	"testing"
	"time"
)

// TestAccents: macOS lists names on FAT with their accents apart (é as two
// characters). What is changed on one side has to get to the other one under
// such names too.
func TestAccents(t *testing.T) {
	for _, name := range []string{"é", "Größe.txt", "a é b.txt", "が.txt", "한글.txt", "plain.txt", "für/x", "für/ü"} {
		for _, keep := range []time.Duration{0, -1} {
			for _, side := range []Side{A, B} {
				p := newPair(t, &Options{KeepOld: keep, MaxDeletes: -1})
				on, off := p.a, p.b
				if side == B {
					on, off = off, on
				}
				step := func(what string) {
					t.Helper()
					r, err := p.s.Sync(ctx)
					if err != nil {
						t.Errorf("%s, KeepOld %v, on %v: %s: %v, %v", name, keep, side, what, r.Done, err)
						return
					}
					a, b := p.a.files(false), p.b.files(false)
					if show(a) != show(b) {
						t.Errorf("%s, KeepOld %v, on %v: %s:\nA:\n%sB:\n%s", name, keep, side, what, show(a), show(b))
					}
				}
				p.write(on, "other=1", name+"=first")
				step("new")
				p.write(on, name+"=second, longer")
				step("edited")
				p.write(off, name+"=third")
				step("edited on the other side")
				if err := os.Rename(on.p(name), on.p("moved")); err != nil {
					t.Fatal(err)
				}
				step("moved")
				if err := os.Rename(on.p("moved"), on.p(name)); err != nil {
					t.Fatal(err)
				}
				step("moved back")
				p.write(on, name+"=mine")
				p.write(off, name+"=yours, longer")
				step("edited on both")
				on.removeAll(name)
				step("deleted")
			}
		}
	}
}
