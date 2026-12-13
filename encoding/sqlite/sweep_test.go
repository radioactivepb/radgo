package sqlite

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

// Errors have sentinels to branch on: ErrFormat for a file that is not a
// database (through *Error), ErrNotFound for a missing table or index,
// and ErrUnsupported for what the reader cannot do.
func TestSentinels(t *testing.T) {
	junk := bytes.Repeat([]byte("not a database "), 100)
	_, err := Open(bytes.NewReader(junk), int64(len(junk)), nil)
	var e *Error
	if !errors.Is(err, ErrFormat) || !errors.As(err, &e) {
		t.Errorf("junk: %v, want an *Error matching ErrFormat", err)
	}
	db, err := OpenFile("testdata/example.db", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("no_such_table"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Table: %v, want ErrNotFound", err)
	}
	if _, err := db.Index("no_such_index"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Index: %v, want ErrNotFound", err)
	}
	files, _ := filepath.Glob("testdata/fixtures/*.db")
	found := false
	for _, f := range files {
		db, err := OpenFile(f, nil)
		if err != nil {
			continue
		}
		for _, e := range db.Schema() {
			if e.Type != "table" {
				continue
			}
			tb, err := db.Table(e.Name)
			if err != nil || !tb.WithoutRowid {
				continue
			}
			found = true
			if _, _, err := tb.Get(1); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s: Get on WITHOUT ROWID table %s: %v, want ErrUnsupported", f, e.Name, err)
			}
		}
	}
	if !found {
		t.Error("no fixture has a WITHOUT ROWID table")
	}
}
