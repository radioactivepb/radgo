package table

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

type fileRec struct {
	ID, Email, Tag string
	N              int64
}

func fileSchema(migrations int, unique bool) Schema[fileRec] {
	s := Schema[fileRec]{Name: "users", Key: func(r fileRec) []byte { return []byte(r.ID) },
		Indexes: []Index[fileRec]{
			{Name: "email", Unique: unique, Key: func(r fileRec) []byte { return []byte(r.Email) }},
			{Name: "tag", Key: func(r fileRec) []byte { return Tuple([]byte(r.Tag), Int64(r.N)) }},
		}}
	for range migrations {
		s.Migrations = append(s.Migrations, func(b []byte) ([]byte, error) { return b, nil })
	}
	return s
}

// testdata/v0.7.1.db.gz was written by a program built with radgo 0.7.1: 20
// records, a unique and a plain index, one migration. Later versions open it.
func TestFileOf071(t *testing.T) {
	z, err := os.ReadFile("testdata/v0.7.1.db.gz")
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		readOnly   bool
		migrations int
		unique     bool
		want       error
	}{
		{true, 1, true, nil},
		{true, 1, false, ErrNewerSchema}, // not kv.ErrReadOnly: opening for writing does not help
		{false, 0, true, ErrNewerSchema},
		{false, 1, false, ErrNewerSchema},
		{false, 1, true, nil},
		{false, 2, false, nil}, // a migration gives the unique index up
	} {
		db, err := kv.Open(path, &kv.Options{ReadOnly: c.readOnly})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Check(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
		col, err := New(db, fileSchema(c.migrations, c.unique))
		if !errors.Is(err, c.want) {
			t.Errorf("%+v: New = %v", c, err)
		}
		if err == nil {
			err = db.View(func(tx *kv.Tx) error {
				if err := col.Check(tx); err != nil {
					return err
				}
				got, _, err := col.Page(tx, Query{Index: "tag", Prefix: Tuple([]byte("t1"))})
				if err != nil || len(got) != 7 || got[2] != (fileRec{"07", "u7@x", "t1", 7}) {
					t.Errorf("%+v: tag t1 = %v, %v", c, got, err)
				}
				return nil
			})
			if err != nil {
				t.Errorf("%+v: %v", c, err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
