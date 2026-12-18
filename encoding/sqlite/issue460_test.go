package sqlite

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Issue #460: a column added with ALTER TABLE ADD COLUMN reads, in rows
// that predate it, as SQLite returns its DEFAULT. Every expected value
// is what sqlite3 3.53.1 gives for SELECT b after
// CREATE TABLE t(a); INSERT ...; ALTER TABLE t ADD COLUMN b <decl>.
func TestIssue460AddColumnDefaults(t *testing.T) {
	for _, c := range []struct {
		decl string
		want any
	}{
		{`INT DEFAULT 7`, int64(7)},
		{`INTEGER DEFAULT 1.0`, int64(1)},
		{`INT DEFAULT 1e2`, int64(100)},
		{`NUMERIC DEFAULT 3.0`, int64(3)},
		{`TEXT DEFAULT (('p'))`, "p"},
		{`INT DEFAULT ((5))`, int64(5)},
		{`DEFAULT "dq"`, "dq"},
		{`BLOB DEFAULT x'0102'`, []byte{0x1, 0x2}},
		{`TEXT DEFAULT 1.50`, "1.50"},
		{`TEXT DEFAULT -1.50`, "-1.50"},
		{`TEXT DEFAULT +1.50`, "1.50"},
		{`TEXT DEFAULT 1e2`, "1e2"},
		{`TEXT DEFAULT 0x10`, "16"},
		{`TEXT DEFAULT -0x10`, "-16"},
		{`TEXT DEFAULT (1.50)`, "1.50"},
		{`TEXT DEFAULT (-1.50)`, "-1.50"},
		{`REAL DEFAULT 1`, float64(1.0)},
		{`INTEGER DEFAULT 1.5`, float64(1.5)},
		{`NUMERIC DEFAULT 1e20`, float64(1e+20)},
		{`INTEGER DEFAULT 1e20`, float64(1e+20)},
		{`INTEGER DEFAULT 9.2233720368547758e18`, float64(9.223372036854776e+18)},
		{`NUMERIC DEFAULT '3.0'`, int64(3)},
		{`TEXT DEFAULT x'41'`, []byte{0x41}},
		{`INTEGER DEFAULT x'41'`, []byte{0x41}},
		{`DEFAULT 1.50`, float64(1.5)},
		{`DEFAULT TRUE`, int64(1)},
		{`TEXT DEFAULT TRUE`, "1"},
		{`TEXT DEFAULT 007`, "7"},
		{`DEFAULT - 5`, int64(-5)},
		{`INT DEFAULT ( (  5 ) )`, int64(5)},
		{`TEXT DEFAULT "x"`, "x"},
		{`DEFAULT NULL`, nil},
		{`TEXT DEFAULT 1_000`, "1000"},
		{`DEFAULT 1E2`, float64(100.0)},
		{`TEXT DEFAULT 1.0e+2`, "1.0e+2"},
		{`TEXT DEFAULT .5`, ".5"},
		{`TEXT DEFAULT 5.`, "5."},
		{`INT DEFAULT 1.0e0`, int64(1)},
		{`NUMERIC DEFAULT 1.5e0`, float64(1.5)},
		{`INT DEFAULT -0.0`, int64(0)},
		{`TEXT DEFAULT -0`, "0"},
		{`INT DEFAULT 99999999999999999999`, float64(1e+20)},
		{`DEFAULT 1.0`, float64(1.0)},
		{`BLOB DEFAULT 1.0`, float64(1.0)},
		{`NUMERIC DEFAULT 2e15`, int64(2000000000000000)},
		{`NUMERIC DEFAULT 9e18`, int64(9000000000000000000)},
		{`NUMERIC DEFAULT '4e15'`, int64(4000000000000000)},
		{`INT DEFAULT '1.0'`, int64(1)},
		{`REAL DEFAULT '1'`, float64(1.0)},
		{`TEXT DEFAULT 9223372036854775807`, "9223372036854775807"},
		{`TEXT DEFAULT 9223372036854775808`, "9223372036854775808"},
		{`TEXT DEFAULT -9223372036854775808`, "-9223372036854775808"},
		{`INT DEFAULT 9223372036854775808`, float64(9.223372036854776e+18)},
		{`INT DEFAULT -9223372036854775808`, int64(-9223372036854775808)},
		{`DEFAULT -9223372036854775808`, int64(-9223372036854775808)},
		{`INT DEFAULT "5"`, int64(5)},
		{`INT DEFAULT ' 5 '`, int64(5)},
		{`DEFAULT -1.0`, float64(-1.0)},
		{`REAL DEFAULT -0`, float64(0.0)},
		{`TEXT DEFAULT -0.0`, "-0.0"},
		{`INT DEFAULT [x]`, "x"},
		{`DEFAULT +'a'`, "a"},
		{`TEXT DEFAULT +5`, "5"},
		{`DEFAULT (+5)`, int64(5)},
		{`TEXT DEFAULT 1.5E+2`, "1.5E+2"},
		{`REAL DEFAULT 0x10`, float64(16.0)},
		{`TEXT DEFAULT 0xFFFFFFFFFFFFFFFF`, "-1"},
		{`INT DEFAULT 1.`, int64(1)},
		{`DEFAULT foo`, "foo"},
		{`INT DEFAULT 1_000`, int64(1000)},
		{`DEFAULT 1_000.5`, float64(1000.5)},
		{`TEXT DEFAULT 1_0e1_0`, "10e10"},
		{`DEFAULT 0x1_0`, int64(16)},
		{`BLOB DEFAULT X'0a0B'`, []byte{0xa, 0xb}},
		{`DEFAULT x''`, []byte{}},
		{`DEFAULT (x'01')`, []byte{0x1}},
		{`DEFAULT (-(5))`, int64(-5)},
		{`DEFAULT (- -5)`, int64(5)},
		{`TEXT DEFAULT (-(1.50))`, "-1.50"},
		{`TEXT DEFAULT 00000000000012345678901`, "12345678901"},
		{`REAL DEFAULT TRUE`, float64(1.0)},
		{`DEFAULT -'5'`, int64(-5)},
		{`TEXT DEFAULT 'abc'`, "abc"},
		{`NUMERIC DEFAULT '1e400'`, math.Inf(1)},
		{`REAL DEFAULT 1e400`, math.Inf(1)},
		{`INT DEFAULT 0x8000000000000000`, int64(-9223372036854775808)},
		{`NUMERIC DEFAULT '0x10'`, "0x10"},
		{`DEFAULT FALSE`, int64(0)},
		{`INT DEFAULT ''`, ""},
	} {
		sql := `CREATE TABLE t(a, b ` + c.decl + `)`
		b := schemaDB(sql, 2)
		b.setPage(2, 0, typeTableLeaf, 0, [][]byte{leafCell(1, []byte{2, 1, 5})}) // one stored column
		data := b.bytes()
		db, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		tab, err := db.Table("t")
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		for row, err := range tab.Rows() {
			if err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
			if got := row.Values[1]; !reflect.DeepEqual(got, c.want) {
				t.Errorf("b %s: got %T %#v, want %T %#v", c.decl, got, got, c.want, c.want)
			}
		}
	}
}

// Issue #460: SQLite reads a zero-length file as an empty database.
func TestIssue460ZeroLengthFile(t *testing.T) {
	db, err := Open(bytes.NewReader(nil), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.Tables()) != 0 || len(db.Schema()) != 0 {
		t.Errorf("tables %v, schema %v; want none", db.Tables(), db.Schema())
	}
	if in := db.Info(); in.PageSize != 4096 || in.PageCount != 0 || in.Encoding != UTF8 {
		t.Errorf("Info = %+v; want PageSize 4096, PageCount 0, UTF8", in)
	}
	st, err := db.Table("sqlite_schema")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range st.Rows() {
		t.Fatalf("schema row in an empty database (err %v)", err)
	}
	if _, err := db.Table("t"); err == nil {
		t.Error("Table(t) in an empty database: no error")
	}

	p := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fdb, err := OpenFile(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := fdb.Close(); err != nil {
		t.Fatal(err)
	}

	// A file shorter than a header but not empty is still refused.
	if _, err := Open(bytes.NewReader([]byte("abc")), 3, nil); err == nil {
		t.Error("3-byte file: no error")
	}
}
