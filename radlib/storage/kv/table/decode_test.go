package table_test

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

type oldShape struct{ ID, N string }

type newShape struct {
	ID string
	N  int
}

// TestTableUndecodable: what the package documentation says of a record that
// no longer decodes, and the way out that it names.
func TestTableUndecodable(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	old := tableNew(t, db, table.Schema[oldShape]{Name: "c", Key: func(v oldShape) []byte { return []byte(v.ID) },
		Indexes: []table.Index[oldShape]{{Name: "n", Key: func(v oldShape) []byte { return []byte(v.N) }}}})
	if err := db.Update(func(tx *kv.Tx) error { return old.Put(tx, oldShape{"bad", "x"}) }); err != nil {
		t.Fatal(err)
	}
	schema := func(index string, m ...table.Migration) table.Schema[newShape] {
		return table.Schema[newShape]{Name: "c", Key: func(v newShape) []byte { return []byte(v.ID) }, Migrations: m,
			Indexes: []table.Index[newShape]{{Name: index, Key: func(v newShape) []byte { return table.Int64(int64(v.N)) }}}}
	}
	c := tableNew(t, db, schema("n"))
	if err := db.Update(func(tx *kv.Tx) error { return c.Put(tx, newShape{"good", 1}) }); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *kv.Tx) error { return c.Put(tx, newShape{"bad", 2}) }); err == nil {
		t.Error("Put replaced it")
	}
	if err := db.Update(func(tx *kv.Tx) error { return c.Delete(tx, []byte("bad")) }); err == nil {
		t.Error("Delete removed it")
	}
	if _, err := table.New(db, schema("m")); err == nil {
		t.Error("New built an index")
	}
	c = tableNew(t, db, schema("n", func(data []byte) ([]byte, error) {
		var v newShape
		if (table.CBOR[newShape]{}).Unmarshal(data, &v) != nil {
			return nil, nil
		}
		return data, nil
	}))
	tableMustCheck(t, db, c)
	if err := db.View(func(tx *kv.Tx) error {
		_, bad, err := c.Get(tx, []byte("bad"))
		if err != nil {
			return err
		}
		v, good, err := c.Get(tx, []byte("good"))
		if bad || !good || v.N != 1 {
			t.Errorf("after the migration: bad %v, good %v %v", bad, good, v)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
