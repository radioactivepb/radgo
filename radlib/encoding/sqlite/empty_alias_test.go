package sqlite

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// TestRowidAliasTablePKDesc: "CREATE TABLE t(x INTEGER, y, PRIMARY
// KEY(x DESC))" makes x an alias for the rowid (sqlite.org/lang_createtable.html,
// "ROWIDs and the INTEGER PRIMARY KEY"); only the column-constraint form
// "x INTEGER PRIMARY KEY DESC" does not. The record stores NULL for an
// alias column, so a reader that misses the alias returns nil for x.
func TestRowidAliasTablePKDesc(t *testing.T) {
	for _, c := range []struct {
		sql   string
		alias bool
	}{
		{"CREATE TABLE t(x INTEGER PRIMARY KEY, y)", true},
		{"CREATE TABLE t(x INTEGER PRIMARY KEY ASC, y)", true},
		{"CREATE TABLE t(x INTEGER PRIMARY KEY DESC, y)", false}, // the documented quirk
		{"CREATE TABLE t(x INTEGER, y, PRIMARY KEY(x))", true},
		{"CREATE TABLE t(x INTEGER, y, PRIMARY KEY(x ASC))", true},
		{"CREATE TABLE t(x INTEGER, y, PRIMARY KEY(x DESC))", true},
	} {
		td, err := parseCreateTable(c.sql)
		if err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		if got := td.cols[0].RowidAlias; got != c.alias {
			t.Errorf("%s: RowidAlias = %v, want %v", c.sql, got, c.alias)
		}
	}
}

// TestEmptyDatabaseEncodingZero: SQLite writes text encoding 0
// (and schema format 0) in the header of a database that has no schema
// yet, for example after only "PRAGMA page_size=512; PRAGMA
// user_version=7" or "PRAGMA journal_mode=WAL". SQLite opens such a file
// as an empty UTF-8 database; Open must too. The bytes below are that
// file as sqlite3 3.53.1 wrote it.
func TestEmptyDatabaseEncodingZero(t *testing.T) {
	hdr, _ := hex.DecodeString("53514c69746520666f726d61742033000200010100402020000000010000000100000000000000000000000000000000000000000000000000000000000000070000000000000000000000000000000000000000000000000000000000000001002e95c9")
	file := make([]byte, 512)
	copy(file, hdr)
	copy(file[100:], []byte{0x0d, 0, 0, 0, 0, 0x02, 0x00, 0})
	db, err := Open(bytes.NewReader(file), int64(len(file)), nil)
	if err != nil {
		t.Fatalf("Open of an empty database written by SQLite (user_version 7, no tables): %v", err)
	}
	if v := db.Info().UserVersion; v != 7 {
		t.Errorf("UserVersion = %d, want 7", v)
	}
	if in := db.Info(); in.Encoding != UTF8 || in.SchemaFormat != 0 {
		t.Errorf("Encoding = %d, SchemaFormat = %d, want %d (UTF8) and the file's 0", in.Encoding, in.SchemaFormat, UTF8)
	}
	if n := len(db.Tables()); n != 0 {
		t.Errorf("%d tables, want 0", n)
	}
}
