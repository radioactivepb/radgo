package sqlite

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"math"
	"strconv"
	"strings"
)

// SchemaEntry is one row of sqlite_schema.
type SchemaEntry struct {
	Type     string // "table", "index", "view" or "trigger"
	Name     string
	Table    string // the table the entry belongs to
	RootPage uint32 // 0 for views, triggers and virtual tables
	SQL      string // empty for automatic indexes
}

// Row is a table row. Rowid is the row's rowid; for WITHOUT ROWID tables it
// is 0.
type Row struct {
	Rowid  int64
	Values []any
}

// Table is a table that can be scanned.
type Table struct {
	db      *DB
	Name    string
	Columns []Column
	// WithoutRowid and Strict are the table options. Virtual tables have no
	// pages of their own and cannot be scanned.
	WithoutRowid  bool
	Strict        bool
	Virtual       bool
	Autoincrement bool
	root          uint32
	stored        []int // record field j holds column stored[j]
	err           error // a problem found while reading the CREATE statement
	byName        map[string]int
}

// Index is an index.
type Index struct {
	db      *DB
	Name    string
	Table   string
	Unique  bool
	Partial bool
	// Columns are the indexed columns or expressions as written. An index
	// entry holds one value for each, then the rowid (or, for a WITHOUT
	// ROWID table, the primary key columns that are not already indexed).
	Columns []string
	root    uint32
	err     error
}

var schemaCols = []string{"type", "name", "tbl_name", "rootpage", "sql"}

func (db *DB) loadSchema() error {
	st := &Table{db: db, Name: "sqlite_schema", root: 1}
	for _, n := range schemaCols {
		st.Columns = append(st.Columns, Column{Name: n})
	}
	st.setup(nil)
	db.tables = map[string]*Table{}
	db.indexes = map[string]*Index{}
	err := st.Scan(func(r Row) bool {
		get := func(i int) string {
			if i < len(r.Values) {
				if s, ok := r.Values[i].(string); ok {
					return s
				}
			}
			return ""
		}
		var root uint32
		if len(r.Values) > 3 {
			if v, ok := r.Values[3].(int64); ok && v >= 0 && v <= math.MaxUint32 {
				root = uint32(v)
			}
		}
		db.schema = append(db.schema, SchemaEntry{get(0), get(1), get(2), root, get(4)})
		return true
	})
	if err != nil {
		return fmt.Errorf("sqlite: reading the schema: %w", err)
	}
	db.tables["sqlite_schema"] = st
	db.tables["sqlite_master"] = st
	for _, e := range db.schema {
		switch e.Type {
		case "table":
			t := db.buildTable(e)
			db.tables[strings.ToLower(e.Name)] = t
		case "index":
			db.indexes[strings.ToLower(e.Name)] = db.buildIndex(e)
		}
	}
	return nil
}

func (db *DB) buildTable(e SchemaEntry) *Table {
	t := &Table{db: db, Name: e.Name, root: e.RootPage}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(e.SQL)), "CREATE VIRTUAL") {
		t.Virtual = true
		return t
	}
	if e.RootPage == 0 {
		t.Virtual = true
	}
	td, err := parseCreateTable(e.SQL)
	if err != nil {
		t.err = err
		return t
	}
	t.Columns = td.cols
	t.WithoutRowid = td.withoutRowid
	t.Strict = td.strict
	t.Autoincrement = td.autoinc
	t.setup(td)
	return t
}

// setup works out which record field holds which column.
func (t *Table) setup(td *tableDef) {
	t.byName = map[string]int{}
	for i, c := range t.Columns {
		if _, dup := t.byName[strings.ToLower(c.Name)]; !dup {
			t.byName[strings.ToLower(c.Name)] = i
		}
	}
	inPK := map[int]bool{}
	if t.WithoutRowid && td != nil {
		for _, i := range td.pk {
			if t.Columns[i].Generated != "virtual" && !inPK[i] {
				t.stored = append(t.stored, i)
			}
			inPK[i] = true
		}
	}
	for i, c := range t.Columns {
		if c.Generated == "virtual" || inPK[i] {
			continue
		}
		t.stored = append(t.stored, i)
	}
}

func (db *DB) buildIndex(e SchemaEntry) *Index {
	ix := &Index{db: db, Name: e.Name, Table: e.Table, root: e.RootPage}
	if e.SQL == "" {
		return ix
	}
	toks := tokenize(e.SQL)
	i := 0
	if i < len(toks) && toks[i].is("CREATE") {
		i++
	}
	if i < len(toks) && toks[i].is("UNIQUE") {
		ix.Unique = true
	}
	for i < len(toks) && !toks[i].is("ON") {
		i++
	}
	for i < len(toks) && !toks[i].isPunct('(') {
		i++
	}
	if i >= len(toks) {
		ix.err = corrupt("index %q: no column list", e.Name)
		return ix
	}
	end := matching(toks, i)
	if end < 0 {
		ix.err = corrupt("index %q: unbalanced parentheses", e.Name)
		return ix
	}
	for _, part := range splitTop(toks[i+1 : end]) {
		if len(part) == 0 {
			continue
		}
		ix.Columns = append(ix.Columns, e.SQL[part[0].start:part[len(part)-1].end])
	}
	if end+1 < len(toks) && toks[end+1].is("WHERE") {
		ix.Partial = true
	}
	return ix
}

// Schema returns the contents of sqlite_schema.
func (db *DB) Schema() []SchemaEntry { return append([]SchemaEntry(nil), db.schema...) }

// Tables returns the names of the tables, in schema order. Internal tables
// such as sqlite_sequence are included.
func (db *DB) Tables() []string {
	var out []string
	for _, e := range db.schema {
		if e.Type == "table" {
			out = append(out, e.Name)
		}
	}
	return out
}

// Table returns the named table (case-insensitively). "sqlite_schema" and
// "sqlite_master" name the schema table.
func (db *DB) Table(name string) (*Table, error) {
	if t := db.tables[strings.ToLower(name)]; t != nil {
		return t, nil
	}
	return nil, fmt.Errorf("%w: no table %q", ErrNotFound, name)
}

// Indexes returns the indexes of a table, in schema order.
func (db *DB) Indexes(table string) []*Index {
	var out []*Index
	for _, e := range db.schema {
		if e.Type == "index" && strings.EqualFold(e.Table, table) {
			out = append(out, db.indexes[strings.ToLower(e.Name)])
		}
	}
	return out
}

// Index returns the named index.
func (db *DB) Index(name string) (*Index, error) {
	if ix := db.indexes[strings.ToLower(name)]; ix != nil {
		return ix, nil
	}
	return nil, fmt.Errorf("%w: no index %q", ErrNotFound, name)
}

// Column returns the position of the named column (case-insensitively), or -1.
func (t *Table) Column(name string) int {
	if i, ok := t.byName[strings.ToLower(name)]; ok {
		return i
	}
	return -1
}

func (t *Table) check() error {
	if t.err != nil {
		return t.err
	}
	if t.Virtual {
		return fmt.Errorf("%w: table %q is virtual and has no pages", ErrUnsupported, t.Name)
	}
	return nil
}

// Scan calls fn for each row in rowid order (primary key order for WITHOUT
// ROWID tables) until it returns false.
func (t *Table) Scan(fn func(Row) bool) error {
	if err := t.check(); err != nil {
		return err
	}
	w := t.db.newWalker()
	err := w.walk(t.root, 0, !t.WithoutRowid, func(c cell) error {
		r, err := t.row(c.rowid, c.payload)
		if err != nil {
			return err
		}
		if !fn(r) {
			return errStop
		}
		return nil
	})
	if err == errStop {
		return nil
	}
	return err
}

// Rows iterates over the rows. A non-nil error ends the iteration.
func (t *Table) Rows() iter.Seq2[Row, error] {
	return func(yield func(Row, error) bool) {
		stopped := false
		err := t.Scan(func(r Row) bool {
			if !yield(r, nil) {
				stopped = true
				return false
			}
			return true
		})
		if err != nil && !stopped {
			yield(Row{}, err)
		}
	}
}

// Get returns the row with the given rowid. It reports false when there is
// none. WITHOUT ROWID tables are not supported.
func (t *Table) Get(rowid int64) (Row, bool, error) {
	if err := t.check(); err != nil {
		return Row{}, false, err
	}
	if t.WithoutRowid {
		return Row{}, false, fmt.Errorf("%w: Get on WITHOUT ROWID table %q", ErrUnsupported, t.Name)
	}
	p, ok, err := t.db.seekRowid(t.root, rowid)
	if err != nil || !ok {
		return Row{}, false, err
	}
	r, err := t.row(rowid, p)
	return r, err == nil, err
}

// Count returns the number of rows.
func (t *Table) Count() (int64, error) {
	var n int64
	err := t.Scan(func(Row) bool { n++; return true })
	return n, err
}

func (t *Table) row(rowid int64, payload []byte) (Row, error) {
	rec, err := decodeRecord(payload, t.db.info.Encoding)
	if err != nil {
		return Row{}, err
	}
	vals := make([]any, len(t.Columns))
	for j, ci := range t.stored {
		if j < len(rec) {
			vals[ci] = rec[j]
			// SQLite stores whole-number REALs as integers and converts
			// them back when reading a REAL-affinity column.
			if n, ok := rec[j].(int64); ok && t.Columns[ci].Affinity == "REAL" {
				vals[ci] = float64(n)
			}
		} else if d := t.Columns[ci].Default; d != nil {
			if b, ok := d.([]byte); ok {
				d = bytes.Clone(b)
			}
			vals[ci] = d
		}
	}
	r := Row{Values: vals}
	if !t.WithoutRowid {
		r.Rowid = rowid
		for i, c := range t.Columns {
			if c.RowidAlias {
				vals[i] = rowid
			}
		}
	}
	return r, nil
}

// Scan calls fn with the values of each index entry, in index order, until it
// returns false.
func (ix *Index) Scan(fn func(entry []any) bool) error {
	if ix.err != nil {
		return ix.err
	}
	if ix.root == 0 {
		return fmt.Errorf("sqlite: index %q has no pages", ix.Name)
	}
	w := ix.db.newWalker()
	err := w.walk(ix.root, 0, false, func(c cell) error {
		rec, err := decodeRecord(c.payload, ix.db.info.Encoding)
		if err != nil {
			return err
		}
		if !fn(rec) {
			return errStop
		}
		return nil
	})
	if err == errStop {
		return nil
	}
	return err
}

// applyAffinity converts a string default as SQLite does when storing it
// in a column of the given affinity: INTEGER, NUMERIC and REAL columns
// take a string that holds a number as that number.
func applyAffinity(s string, aff string) any {
	switch aff {
	case "INTEGER", "NUMERIC", "REAL":
		if n, ok := textNumber(s); ok {
			return numAffinity(n, aff)
		}
	}
	return s
}

// textNumber parses a string as SQLite's numeric affinity does: spaces
// around a decimal number are allowed, hexadecimal is not.
func textNumber(s string) (any, bool) {
	t := strings.Trim(s, " \t\n\r\f\v")
	if len(t) > 1 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X') {
		return nil, false
	}
	return parseNumber(t)
}

// numAffinity converts a numeric default (int64 or float64) for a column
// of the given affinity: a whole real within int64 range is an integer in
// INTEGER and NUMERIC columns, an integer is a real in REAL columns, and a
// number is its decimal text in TEXT columns.
func numAffinity(v any, aff string) any {
	switch n := v.(type) {
	case int64:
		switch aff {
		case "REAL":
			return float64(n)
		case "TEXT":
			return strconv.FormatInt(n, 10)
		}
	case float64:
		switch aff {
		case "INTEGER", "NUMERIC":
			if n == math.Trunc(n) && n >= -0x1p63 && n < 0x1p63 {
				return int64(n)
			}
		case "TEXT":
			return strconv.FormatFloat(n, 'g', -1, 64)
		}
	}
	return v
}

// parseNumber parses a SQL numeric literal.
func parseNumber(s string) (any, bool) {
	if s == "" {
		return nil, false
	}
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		u, err := strconv.ParseUint(s[2:], 16, 64)
		if err != nil {
			return nil, false
		}
		return int64(u), true
	}
	neg := false
	t := s
	if t[0] == '+' || t[0] == '-' {
		neg = t[0] == '-'
		t = t[1:]
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if t != "" && (t[0] >= '0' && t[0] <= '9' || t[0] == '.') {
		// Out of range is ±Inf or 0, as in SQLite (1e400 is Inf).
		if f, err := strconv.ParseFloat(t, 64); err == nil || errors.Is(err, strconv.ErrRange) {
			if neg {
				f = -f
			}
			return f, true
		}
	}
	return nil, false
}
