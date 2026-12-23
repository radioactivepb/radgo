package filesync

import (
	"errors"
	"os"
	"testing"
)

// The package doc's promise for hard links: they become separate files on
// the other side, and when several are deleted there, each sync deletes
// one link here and reports the rest with ErrChanged, until all are gone.
// Where the file system keeps times in whole seconds (HFS+), one sync may
// delete several.
func TestHardLinksDeleted(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.b, "x=1", "keep1=k", "keep2=k", "keep3=k", "keep4=k")
	for _, n := range []string{"y", "z"} {
		if err := os.Link(p.b.p("x"), p.b.p(n)); err != nil {
			t.Skipf("no hard links here: %v", err)
		}
	}
	p.sync()
	keep := []string{"keep1=k", "keep2=k", "keep3=k", "keep4=k"}
	p.wantBoth(append([]string{"x=1", "y=1", "z=1"}, keep...)...)
	for _, n := range []string{"x", "y", "z"} {
		if err := p.a.removeAll(n); err != nil {
			t.Fatal(err)
		}
	}
	left := 3
	for i := 0; left > 0; i++ {
		r, err := p.s.Sync(ctx)
		if err != nil && !errors.Is(err, ErrIncomplete) {
			t.Fatalf("sync %d: %v", i+1, err)
		}
		n := 0
		for _, name := range []string{"x", "y", "z"} {
			if _, err := os.Lstat(p.b.p(name)); err == nil {
				n++
			}
		}
		if n >= left {
			t.Fatalf("sync %d: %d links left on B, of %d before (%+v)", i+1, n, left, r)
		}
		left = n
		if left > 0 {
			reported := 0
			for _, name := range []string{"x", "y", "z"} {
				if has(r.Failed, B, name, ErrChanged) {
					reported++
				}
			}
			if !errors.Is(err, ErrIncomplete) || reported != left {
				t.Errorf("sync %d: %d of %d remaining links reported with ErrChanged, err %v (%+v)", i+1, reported, left, err, r)
			}
		}
	}
	p.sync()
	p.wantBoth(keep...)
}
