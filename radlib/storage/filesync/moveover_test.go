package filesync

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// A file moved over another one keeps its content, so it does not count as
// deleted, whatever it replaces.
func TestMoveOverIsNoDeletion(t *testing.T) {
	p := newPair(t, nil)
	for i := range 20 {
		p.write(p.a, fmt.Sprintf("new/%02d=new content %02d", i, i), fmt.Sprintf("archive/%02d=old %02d", i, i))
	}
	p.write(p.a, "gone=1")
	p.sync()
	for i := range 20 {
		if err := os.Rename(p.a.p(fmt.Sprintf("new/%02d", i)), p.a.p(fmt.Sprintf("archive/%02d", i))); err != nil {
			t.Fatal(err)
		}
	}
	p.a.removeAll("gone")
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Deletes != [2]int{0, 1} || pl.Stop != nil {
		t.Fatalf("Deletes = %v, Stop = %v; want only the file that is gone", pl.Deletes, pl.Stop)
	}
	p.sync()
	if got := p.b.files(false); !reflect.DeepEqual(got, p.a.files(false)) || got["archive/07"] != "new content 07" || got["new/07"] != "" {
		t.Errorf("B holds\n%s", show(got))
	}

	// One new place covers one deletion, not all with that content.
	p.write(p.a, "x=same", "y=same", "z=other")
	p.sync()
	p.a.removeAll("x")
	if err := os.Rename(p.a.p("y"), p.a.p("z")); err != nil {
		t.Fatal(err)
	}
	if pl, err = p.s.Plan(ctx); err != nil || pl.Deletes != [2]int{0, 1} {
		t.Errorf("Deletes = %v, %v", pl.Deletes, err)
	}
}

// A file moved over another one is not deleted under its old name while the
// new version has not arrived.
func TestFailedReplaceKeepsOriginal(t *testing.T) {
	p := newPair(t, &Options{KeepOld: -1})
	p.write(p.a, "x=precious", "z=old", "y=1")
	p.sync()
	if err := os.Rename(p.a.p("x"), p.a.p("z")); err != nil {
		t.Fatal(err)
	}
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if op == "create" && side == B && strings.Contains(paths[0], "-t") {
				return errors.New("no")
			}
			return nil
		}}
	}
	if _, err := p.s.Sync(ctx); !errors.Is(err, ErrIncomplete) {
		t.Errorf("Sync: %v", err)
	}
	p.want(p.b, "x=precious", "z=old", "y=1")
	p.s.wrap = nil
	p.sync()
	p.wantBoth("z=precious", "y=1")
}
