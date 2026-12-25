package table

import (
	"errors"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

type layoutRec struct{ ID, F string }

func layoutSchema(migrations int) Schema[layoutRec] {
	s := Schema[layoutRec]{Name: "e", Key: func(r layoutRec) []byte { return []byte(r.ID) },
		Indexes: []Index[layoutRec]{{Name: "f", Key: func(r layoutRec) []byte { return []byte(r.F) }}}}
	for range migrations {
		s.Migrations = append(s.Migrations, func(b []byte) ([]byte, error) { return b, nil })
	}
	return s
}

// What a later version may mark must stop this one.
func TestNewerLayout(t *testing.T) {
	for _, mark := range []func(*kv.Bucket) error{
		func(b *kv.Bucket) error { return b.Put([]byte(metaFmt), []byte{2}) },
		func(b *kv.Bucket) error { return b.Put([]byte(metaIdx+"f"), []byte{0, 2}) },
	} {
		db, err := kv.Open(filepath.Join(t.TempDir(), "db"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := New(db, layoutSchema(0)); err != nil {
			t.Fatal(err)
		}
		if err := db.Update(func(tx *kv.Tx) error {
			b, err := tx.Bucket("e")
			if err != nil {
				return err
			}
			return mark(b)
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := New(db, layoutSchema(0)); !errors.Is(err, ErrNewerSchema) {
			t.Errorf("New = %v, want ErrNewerSchema", err)
		}
	}
}

func TestAfterOfAnotherIndex(t *testing.T) {
	db, err := kv.Open(filepath.Join(t.TempDir(), "db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := New(db, layoutSchema(0))
	if err != nil {
		t.Fatal(err)
	}
	q := Query{Index: "f", Limit: 1}
	if err := db.Update(func(tx *kv.Tx) error {
		for _, id := range []string{"1", "2", "3"} {
			if err := c.Put(tx, layoutRec{id, id}); err != nil {
				return err
			}
		}
		_, q.After, err = c.Page(tx, q)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if c, err = New(db, layoutSchema(1)); err != nil { // builds the index again
		t.Fatal(err)
	}
	db.View(func(tx *kv.Tx) error {
		for _, q := range []Query{q, {After: q.After}, {Index: "f", Reverse: true, After: q.After}} {
			if got, _, err := c.Page(tx, q); !errors.Is(err, ErrAfter) {
				t.Errorf("Page(%+v) = %v, %v, want ErrAfter", q, got, err)
			}
		}
		// As from a link's empty parameter: the first page.
		for _, reverse := range []bool{false, true} {
			if got, _, err := c.Page(tx, Query{Index: "f", Reverse: reverse, After: []byte{}}); err != nil || len(got) != 3 {
				t.Errorf("Page after nothing = %v, %v", got, err)
			}
		}
		return nil
	})
}
