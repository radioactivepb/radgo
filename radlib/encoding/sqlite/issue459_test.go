package sqlite

import (
	"bytes"
	"testing"
)

// Issue #459: a quoted type name is dequoted as SQLite does, so
// x "INTEGER" PRIMARY KEY is a rowid alias. Expected values checked
// against sqlite3 3.53.1 (typeof(x), x and PRAGMA table_info type).
func TestIssue459QuotedIntegerPrimaryKey(t *testing.T) {
	for _, c := range []struct {
		sql, typ string
		alias    bool
	}{
		{`CREATE TABLE t(x INTEGER PRIMARY KEY, y)`, "INTEGER", true},
		{`CREATE TABLE t(x "INTEGER" PRIMARY KEY, y)`, "INTEGER", true},
		{`CREATE TABLE t(x [INTEGER] PRIMARY KEY, y)`, "INTEGER", true},
		{"CREATE TABLE t(x `integer` PRIMARY KEY, y)", "integer", true},
		{`CREATE TABLE t(x 'INTEGER' PRIMARY KEY, y)`, "INTEGER", true},
		{`CREATE TABLE t([x] [INTEGER], y, PRIMARY KEY([x]))`, "INTEGER", true},
		{`CREATE TABLE t(x "VAR" CHAR PRIMARY KEY, y)`, "VAR", false},
		{`CREATE TABLE t(x [INTEGER](10) PRIMARY KEY, y)`, "INTEGER](10", false},
		{`CREATE TABLE t(x "INT" EGER PRIMARY KEY, y)`, "INT", false},
		{`CREATE TABLE t(x "a""b" PRIMARY KEY, y)`, `a"b`, false},
	} {
		b := schemaDB(c.sql, 2)
		// rowid 7, record (NULL, 5): header size 3, serial types 0 and 1.
		b.setPage(2, 0, typeTableLeaf, 0, [][]byte{leafCell(7, []byte{3, 0, 1, 5})})
		data := b.bytes()
		db, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		tab, err := db.Table("t")
		if err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		col := tab.Columns[0]
		if col.Type != c.typ || col.RowidAlias != c.alias {
			t.Errorf("%s: Type %q RowidAlias %v, want %q %v", c.sql, col.Type, col.RowidAlias, c.typ, c.alias)
		}
		var want any
		if c.alias {
			want = int64(7)
		}
		for row, err := range tab.Rows() {
			if err != nil {
				t.Fatalf("%s: %v", c.sql, err)
			}
			if row.Values[0] != want {
				t.Errorf("%s: x = %#v, want %#v", c.sql, row.Values[0], want)
			}
		}
	}
}
