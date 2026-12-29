package table_test

import (
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
	"testing"
)

func TestPageDecodeBoundary(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	old := tableNew(t, db, table.Schema[oldShape]{Name: "tasks", Key: func(v oldShape) []byte { return []byte(v.ID) }, Indexes: []table.Index[oldShape]{{Name: "status", Key: func(v oldShape) []byte { return []byte("open") }}}})
	if err := db.Update(func(tx *kv.Tx) error { return old.Put(tx, oldShape{"b", "legacy"}) }); err != nil {
		t.Fatal(err)
	}
	c := tableNew(t, db, table.Schema[newShape]{Name: "tasks", Key: func(v newShape) []byte { return []byte(v.ID) }, Indexes: []table.Index[newShape]{{Name: "status", Key: func(v newShape) []byte { return []byte("open") }}}})
	if err := db.Update(func(tx *kv.Tx) error {
		for _, id := range []string{"a", "c"} {
			if err := c.Put(tx, newShape{id, 1}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx *kv.Tx) error {
		for _, index := range []string{"", "status"} {
			for _, reverse := range []bool{false, true} {
				q := table.Query{Index: index, Reverse: reverse, Limit: 1}
				items, next, err := c.Page(tx, q)
				want := "a"
				if reverse {
					want = "c"
				}
				if err != nil || len(items) != 1 || items[0].ID != want || len(next) == 0 {
					t.Errorf("first page (%q, reverse=%v): %v, %x, %v", index, reverse, items, next, err)
					continue
				}
				q.After = next
				if _, _, err = c.Page(tx, q); err == nil {
					t.Error("second page should report the legacy record")
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
