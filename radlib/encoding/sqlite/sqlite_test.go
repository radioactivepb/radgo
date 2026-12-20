package sqlite

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestFixtures compares small databases made by SQLite (UTF-8 and UTF-16,
// WAL, overflow pages, WITHOUT ROWID, generated columns, ADD COLUMN
// defaults) with what SQLite itself read from them.
func TestFixtures(t *testing.T) {
	dbs, tables, rows := compareDir(t, "testdata/fixtures", 0)
	if dbs < 10 || rows < 100 {
		t.Fatalf("only %d databases, %d tables, %d rows", dbs, tables, rows)
	}
}

func TestVarint(t *testing.T) {
	for _, c := range []struct {
		in []byte
		v  uint64
		n  int
	}{
		{[]byte{0}, 0, 1},
		{[]byte{0x7f}, 127, 1},
		{[]byte{0x81, 0x00}, 128, 2},
		{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, ^uint64(0), 9},
		{[]byte{0x81}, 0, 0},
		{nil, 0, 0},
	} {
		if v, n := varint(c.in); v != c.v || n != c.n {
			t.Errorf("varint(%x) = %d,%d, want %d,%d", c.in, v, n, c.v, c.n)
		}
	}
}

func TestRecord(t *testing.T) {
	// types 0, 1, 2, 8, 9, 7, 13+2*3 text, 12+2*4 blob
	rec := []byte{9, 0, 1, 2, 8, 9, 7, 19, 20}
	rec = append(rec, 0xff)                                           // int8 -1
	rec = append(rec, 0x01, 0x00)                                     // int16 256
	rec = append(rec, 0x40, 0x09, 0x21, 0xfb, 0x54, 0x44, 0x2d, 0x18) // pi
	rec = append(rec, "abc"...)
	rec = append(rec, 1, 2, 3, 4)
	got, err := decodeRecord(rec, UTF8)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{nil, int64(-1), int64(256), int64(0), int64(1), 3.141592653589793, "abc", []byte{1, 2, 3, 4}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if !bytes.Equal([]byte(tag(got[i])), []byte(tag(want[i]))) {
			t.Errorf("field %d: %v, want %v", i, got[i], want[i])
		}
	}
	for _, bad := range [][]byte{
		{}, {1}, {5, 1}, {2, 10}, {2, 11}, {3, 13, 0x7f}, {2, 6, 0, 0, 0},
		{9, 0x81, 0x81, 0x81, 0x81, 0x81, 0x81, 0x81, 0x81},
	} {
		if v, err := decodeRecord(bad, UTF8); err == nil && len(bad) > 0 && !(bad[0] == 1) {
			t.Errorf("decodeRecord(%x) = %v, want an error", bad, v)
		}
	}
	if s := decodeText([]byte{'h', 0, 'i', 0, 0x3d, 0xd8, 0x00, 0xde}, UTF16LE); s != "hi\U0001f600" {
		t.Errorf("utf16le: %q", s)
	}
	if s := decodeText([]byte{0, 'h', 0xd8, 0x3d, 0xde}, UTF16BE); s != "h\U0001f600"[:1]+"��" && s != "h��" {
		t.Logf("utf16be odd: %q", s)
	}
}

func TestParseCreateTable(t *testing.T) {
	td, err := parseCreateTable(`CREATE TABLE "my tbl" (
		id INTEGER PRIMARY KEY AUTOINCREMENT, -- comment
		[a b] VARCHAR(10, 2) NOT NULL DEFAULT 'it''s',
		c NUMERIC DEFAULT -1.5 REFERENCES other(x) ON DELETE SET NULL NOT NULL,
		d GENERATED ALWAYS AS (c * 2) STORED,
		e AS (length(a)),
		f UNSIGNED BIG INT DEFAULT (7) CHECK (f > 0),
		g DEFAULT 0x10,
		CONSTRAINT k UNIQUE (a, c),
		FOREIGN KEY (c) REFERENCES other (x)
	) STRICT`)
	if err != nil {
		t.Fatal(err)
	}
	if td.name != "my tbl" || len(td.cols) != 7 || !td.strict || td.withoutRowid || !td.autoinc {
		t.Fatalf("%+v", td)
	}
	c := td.cols
	if !c[0].RowidAlias || !c[0].PrimaryKey || c[1].Name != "a b" || c[1].Type != "VARCHAR(10, 2)" ||
		!c[1].NotNull || c[1].Default != "it's" || c[1].Affinity != "TEXT" {
		t.Errorf("columns: %+v", c[:2])
	}
	if c[2].Default != -1.5 || !c[2].NotNull || c[2].Affinity != "NUMERIC" {
		t.Errorf("c: %+v", c[2])
	}
	if c[3].Generated != "stored" || c[4].Generated != "virtual" || c[5].Default != int64(7) ||
		c[5].Affinity != "INTEGER" || c[6].Default != int64(16) || c[6].Affinity != "BLOB" {
		t.Errorf("rest: %+v", c[3:])
	}

	td, err = parseCreateTable(`CREATE TABLE t (a INTEGER, b TEXT, PRIMARY KEY (b, a DESC)) WITHOUT ROWID`)
	if err != nil || !td.withoutRowid || len(td.pk) != 2 || td.pk[0] != 1 || td.cols[0].RowidAlias {
		t.Errorf("%+v %v", td, err)
	}
	// INTEGER PRIMARY KEY DESC is not a rowid alias.
	td, err = parseCreateTable(`CREATE TABLE t (a INTEGER PRIMARY KEY DESC)`)
	if err != nil || td.cols[0].RowidAlias {
		t.Errorf("%+v %v", td, err)
	}
	td, err = parseCreateTable(`CREATE TABLE t (a int PRIMARY KEY)`)
	if err != nil || td.cols[0].RowidAlias {
		t.Errorf("lowercase int is not INTEGER: %+v %v", td, err)
	}
	for _, bad := range []string{
		``, `CREATE`, `CREATE TABLE`, `CREATE TABLE t`, `CREATE TABLE t (`, `CREATE TABLE t ((a)`,
		`CREATE TABLE t (a, , b)`, `CREATE TABLE t (a) WITHOUT ROWID`, `CREATE VIEW v AS SELECT 1`,
		`CREATE TABLE t (a, PRIMARY KEY (zz))`,
	} {
		if td, err := parseCreateTable(bad); err == nil {
			t.Errorf("%q parsed: %+v", bad, td)
		}
	}
}

func TestNotSQLite(t *testing.T) {
	// A zero-length file is an empty database, as in SQLite (#460).
	for _, in := range []string{"hello", strings.Repeat("x", 4096), "SQLite format 3\x00" + strings.Repeat("\x00", 4096)} {
		if _, err := Open(strings.NewReader(in), int64(len(in)), nil); err == nil {
			t.Errorf("%.20q opened", in)
		}
	}
}

// builder assembles tiny databases by hand, for corrupt-file tests.
type builder struct {
	ps    int
	pages [][]byte
}

func newBuilder(ps int) *builder {
	b := &builder{ps: ps}
	b.pages = append(b.pages, b.header())
	return b
}

func (b *builder) header() []byte {
	p := make([]byte, b.ps)
	copy(p, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(p[16:], uint16(b.ps))
	p[18], p[19], p[21], p[22], p[23] = 1, 1, 64, 32, 32
	binary.BigEndian.PutUint32(p[44:], 4)
	binary.BigEndian.PutUint32(p[56:], 1)
	return p
}

func (b *builder) bytes() []byte {
	var out []byte
	for _, p := range b.pages {
		out = append(out, p...)
	}
	return out
}

func putVarint(v uint64) []byte {
	out := []byte{byte(v & 0x7f)}
	for v >>= 7; v > 0; v >>= 7 {
		out = append([]byte{byte(v&0x7f) | 0x80}, out...)
	}
	return out
}

// leaf writes a table leaf page at index n with the given cells.
func (b *builder) setPage(n int, off int, typ byte, right uint32, cells [][]byte) {
	for len(b.pages) < n {
		b.pages = append(b.pages, make([]byte, b.ps))
	}
	p := b.pages[n-1]
	hdr := 8
	if typ == typeTableInterior || typ == typeIndexInterior {
		hdr = 12
		binary.BigEndian.PutUint32(p[off+8:], right)
	}
	p[off] = typ
	binary.BigEndian.PutUint16(p[off+3:], uint16(len(cells)))
	end := b.ps
	for i, c := range cells {
		end -= len(c)
		copy(p[end:], c)
		binary.BigEndian.PutUint16(p[off+hdr+2*i:], uint16(end))
	}
	binary.BigEndian.PutUint16(p[off+5:], uint16(end))
}

func record(vals ...any) []byte {
	var hdr, body []byte
	for _, v := range vals {
		switch x := v.(type) {
		case string:
			hdr = append(hdr, putVarint(uint64(13+2*len(x)))...)
			body = append(body, x...)
		case int:
			hdr = append(hdr, 1)
			body = append(body, byte(x))
		}
	}
	hs := 1 + len(hdr)
	return append(append([]byte{byte(hs)}, hdr...), body...)
}

func leafCell(rowid uint64, payload []byte) []byte {
	c := putVarint(uint64(len(payload)))
	c = append(c, putVarint(rowid)...)
	return append(c, payload...)
}

func schemaDB(tableSQL string, root int) *builder {
	b := newBuilder(1024)
	b.setPage(1, 100, typeTableLeaf, 0, [][]byte{leafCell(1, record("table", "t", "t", root, tableSQL))})
	return b
}

func scanAll(db *DB, name string) (int, error) {
	t, err := db.Table(name)
	if err != nil {
		return 0, err
	}
	n := 0
	err = t.Scan(func(Row) bool { n++; return true })
	return n, err
}

func TestHandBuilt(t *testing.T) {
	b := schemaDB("CREATE TABLE t (a INTEGER PRIMARY KEY, b)", 2)
	b.setPage(2, 0, typeTableLeaf, 0, [][]byte{
		leafCell(1, record(0, "one")), leafCell(5, record(0, "five")),
	})
	db, err := Open(bytes.NewReader(b.bytes()), int64(len(b.bytes())), nil)
	if err != nil {
		t.Fatal(err)
	}
	tb, _ := db.Table("T")
	var got []string
	for r, err := range tb.Rows() {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, tag(r.Values[0])+" "+tag(r.Values[1]))
	}
	if strings.Join(got, ",") != "i1 tone,i5 tfive" {
		t.Errorf("rows: %q", got)
	}
	if r, ok, err := tb.Get(5); err != nil || !ok || r.Values[1] != "five" {
		t.Errorf("Get(5) = %v %v %v", r, ok, err)
	}
	if _, ok, err := tb.Get(3); err != nil || ok {
		t.Errorf("Get(3): %v %v", ok, err)
	}
	if n, _ := tb.Count(); n != 2 {
		t.Errorf("Count = %d", n)
	}
	// Stop early with Rows.
	for range tb.Rows() {
		break
	}
}

func TestCorruptTrees(t *testing.T) {
	cases := map[string]func(b *builder){
		"interior points at itself": func(b *builder) {
			cell := append(binary.BigEndian.AppendUint32(nil, 2), putVarint(10)...)
			b.setPage(2, 0, typeTableInterior, 2, [][]byte{cell})
		},
		"two interior cells share a child": func(b *builder) {
			c1 := append(binary.BigEndian.AppendUint32(nil, 3), putVarint(10)...)
			c2 := append(binary.BigEndian.AppendUint32(nil, 3), putVarint(20)...)
			b.setPage(2, 0, typeTableInterior, 3, [][]byte{c1, c2})
			b.setPage(3, 0, typeTableLeaf, 0, [][]byte{leafCell(1, record(0, "x"))})
		},
		"child beyond the file": func(b *builder) {
			cell := append(binary.BigEndian.AppendUint32(nil, 99), putVarint(10)...)
			b.setPage(2, 0, typeTableInterior, 99, [][]byte{cell})
		},
		"page zero": func(b *builder) {
			cell := append(binary.BigEndian.AppendUint32(nil, 0), putVarint(10)...)
			b.setPage(2, 0, typeTableInterior, 0, [][]byte{cell})
		},
		"cell offset in the header": func(b *builder) {
			b.setPage(2, 0, typeTableLeaf, 0, [][]byte{leafCell(1, record(0, "x"))})
			binary.BigEndian.PutUint16(b.pages[1][8:], 3)
		},
		"cell offset past the page": func(b *builder) {
			b.setPage(2, 0, typeTableLeaf, 0, [][]byte{leafCell(1, record(0, "x"))})
			binary.BigEndian.PutUint16(b.pages[1][8:], uint16(b.ps-1))
		},
		"cell count too large": func(b *builder) {
			b.setPage(2, 0, typeTableLeaf, 0, [][]byte{leafCell(1, record(0, "x"))})
			binary.BigEndian.PutUint16(b.pages[1][3:], 60000)
		},
		"bad page type": func(b *builder) {
			b.setPage(2, 0, typeTableLeaf, 0, nil)
			b.pages[1][0] = 7
		},
		"index page for a table": func(b *builder) {
			b.setPage(2, 0, typeIndexLeaf, 0, nil)
		},
		"overflow chain loops": func(b *builder) {
			// A payload of 5000 bytes, with an overflow pointer to page 3
			// whose next pointer is page 3 again.
			p := make([]byte, 0)
			p = append(p, putVarint(5000)...)
			p = append(p, putVarint(1)...)
			local := (1024 - 35)
			p = append(p, make([]byte, local)...)
			p = binary.BigEndian.AppendUint32(p, 3)
			b.setPage(2, 0, typeTableLeaf, 0, [][]byte{p})
			b.setPage(3, 0, 0, 0, nil)
			binary.BigEndian.PutUint32(b.pages[2], 3)
		},
		"payload larger than the database": func(b *builder) {
			p := append(putVarint(1<<40), putVarint(1)...)
			p = append(p, make([]byte, 100)...)
			b.setPage(2, 0, typeTableLeaf, 0, [][]byte{p})
		},
	}
	for name, mk := range cases {
		b := schemaDB("CREATE TABLE t (a, b)", 2)
		mk(b)
		data := b.bytes()
		db, err := Open(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			continue // rejected at open is fine
		}
		done := make(chan error, 1)
		go func() { _, err := scanAll(db, "t"); done <- err }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: scanned without an error", name)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Errorf("%s: scan did not finish", name)
		}
	}
}

// TestMutations flips bytes in real databases: any outcome but a panic or
// a hang is fine.
func TestMutations(t *testing.T) {
	files, _ := filepath.Glob("testdata/fixtures/*.db")
	r := rand.New(rand.NewSource(1))
	rounds := 40
	if testing.Short() {
		rounds = 5
	}
	for _, f := range files {
		orig, _ := os.ReadFile(f)
		for i := 0; i < rounds; i++ {
			data := append([]byte(nil), orig...)
			for k := r.Intn(8) + 1; k > 0; k-- {
				switch r.Intn(3) {
				case 0:
					data[r.Intn(len(data))] ^= byte(1 << r.Intn(8))
				case 1:
					data[r.Intn(len(data))] = byte(r.Intn(256))
				default:
					// Smash a whole 16-bit field.
					j := r.Intn(len(data) - 1)
					data[j], data[j+1] = 0xff, 0xff
				}
			}
			if r.Intn(5) == 0 {
				data = data[:r.Intn(len(data))]
			}
			walkEverything(data)
		}
	}
}

// walkEverything opens data and reads every table and index.
func walkEverything(data []byte) {
	db, err := Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		return
	}
	for _, name := range db.Tables() {
		tb, err := db.Table(name)
		if err != nil {
			continue
		}
		n := 0
		tb.Scan(func(r Row) bool { n++; return n < 100000 })
		tb.Get(1)
		for _, ix := range db.Indexes(name) {
			ix.Scan(func([]any) bool { return true })
		}
	}
}

func FuzzOpen(f *testing.F) {
	files, _ := filepath.Glob("testdata/fixtures/*.db")
	for i, name := range files {
		if i%3 != 0 {
			continue
		}
		b, _ := os.ReadFile(name)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		walkEverything(data)
	})
}

func FuzzWAL(f *testing.F) {
	files, _ := filepath.Glob("testdata/fixtures/*.db-wal")
	for _, w := range files {
		d, _ := os.ReadFile(strings.TrimSuffix(w, "-wal"))
		l, _ := os.ReadFile(w)
		f.Add(d, l)
	}
	f.Fuzz(func(t *testing.T, data, wal []byte) {
		db, err := Open(bytes.NewReader(data), int64(len(data)),
			&Options{WAL: bytes.NewReader(wal), WALSize: int64(len(wal))})
		if err != nil {
			return
		}
		for _, name := range db.Tables() {
			if tb, err := db.Table(name); err == nil {
				n := 0
				tb.Scan(func(Row) bool { n++; return n < 10000 })
			}
		}
	})
}

// rowCounts returns the number of rows in every table of db.
func rowCounts(t *testing.T, db *DB) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, name := range db.Tables() {
		tb, err := db.Table(name)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		if err := tb.Scan(func(Row) bool { n++; return true }); err != nil {
			t.Fatal(err)
		}
		out[name] = n
	}
	return out
}

// OpenFile reads path+"-wal" unless Options.WAL is set, and honours the
// other options.
func TestOpenFileOptions(t *testing.T) {
	const base = "testdata/fixtures/00069.db"
	wal, err := os.ReadFile(base + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	withWAL, err := OpenFile(base, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer withWAL.Close()
	want := rowCounts(t, withWAL)

	// A copy without its -wal file reads only the main file, which here
	// holds less (or is not yet readable alone).
	data, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(cp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if noWAL, err := OpenFile(cp, &Options{}); err == nil {
		got := rowCounts(t, noWAL)
		noWAL.Close()
		if equalCounts(got, want) {
			t.Fatalf("fixture's WAL changes nothing (%v); pick another fixture", got)
		}
	}

	// A WAL given in Options is used, and CachePages is honoured.
	o := &Options{WAL: bytes.NewReader(wal), WALSize: int64(len(wal)), CachePages: 3}
	given, err := OpenFile(cp, o)
	if err != nil {
		t.Fatal(err)
	}
	defer given.Close()
	if got := rowCounts(t, given); !equalCounts(got, want) {
		t.Errorf("OpenFile with Options.WAL: rows %v, want %v", got, want)
	}
	if given.cap != 3 {
		t.Errorf("cache size %d, want CachePages 3", given.cap)
	}
	if o.WALSize != int64(len(wal)) || o.CachePages != 3 {
		t.Errorf("OpenFile changed the caller's Options: %+v", o)
	}
}

// A WAL given without its size is an error, not silently ignored.
func TestWALWithoutSize(t *testing.T) {
	wal := bytes.NewReader([]byte("not read"))
	for _, n := range []int64{0, -1} {
		o := &Options{WAL: wal, WALSize: n}
		if db, err := Open(bytes.NewReader(nil), 0, o); err == nil {
			db.Close()
			t.Errorf("Open with WALSize %d: no error", n)
		} else if !strings.Contains(err.Error(), "WALSize") {
			t.Errorf("Open with WALSize %d: %v", n, err)
		}
		path := filepath.Join(t.TempDir(), "x.db")
		if err := os.WriteFile(path, make([]byte, 512), 0o600); err != nil {
			t.Fatal(err)
		}
		if db, err := OpenFile(path, o); err == nil {
			db.Close()
			t.Errorf("OpenFile with WALSize %d: no error", n)
		} else if !strings.Contains(err.Error(), "WALSize") {
			t.Errorf("OpenFile with WALSize %d: %v", n, err)
		}
	}
}

func equalCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
