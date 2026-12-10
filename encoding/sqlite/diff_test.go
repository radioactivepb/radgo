package sqlite

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// expected is the JSON written by testdata/gen/gen.py: what SQLite itself
// reads from each database.
type expected struct {
	PageSize int    `json:"page_size"`
	Encoding string `json:"encoding"`
	Tables   map[string]struct {
		Error   string            `json:"error"`
		Columns []string          `json:"columns"`
		Rowid   bool              `json:"rowid"`
		Rows    [][][]string      `json:"-"`
		RawRows []json.RawMessage `json:"rows"`
	} `json:"tables"`
	Indexes map[string]string `json:"indexes"`
}

func tag(v any) string {
	switch x := v.(type) {
	case nil:
		return "n"
	case int64:
		return "i" + strconv.FormatInt(x, 10)
	case float64:
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], math.Float64bits(x))
		return "f" + hex.EncodeToString(b[:])
	case string:
		return "t" + x
	case []byte:
		return "b" + hex.EncodeToString(x)
	}
	return fmt.Sprintf("?%T", v)
}

func compareDir(t *testing.T, dir string, limit int) (dbs, tables, rows int) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(files)
	for _, jf := range files {
		if limit > 0 && dbs >= limit {
			break
		}
		base := strings.TrimSuffix(jf, ".json")
		raw, err := os.ReadFile(jf)
		if err != nil {
			t.Fatal(err)
		}
		var exp expected
		if err := json.Unmarshal(raw, &exp); err != nil {
			t.Fatalf("%s: %v", jf, err)
		}
		dbs++
		db, err := OpenFile(base+".db", nil)
		if err != nil {
			t.Errorf("%s: %v", base, err)
			continue
		}
		in := db.Info()
		wantEnc := map[string]int{"UTF-8": UTF8, "UTF-16le": UTF16LE, "UTF-16be": UTF16BE}[exp.Encoding]
		if in.PageSize != exp.PageSize || in.Encoding != wantEnc {
			t.Errorf("%s: page size %d enc %d, want %d %d", base, in.PageSize, in.Encoding, exp.PageSize, wantEnc)
		}
		for name, et := range exp.Tables {
			tb, err := db.Table(name)
			if err != nil {
				t.Errorf("%s: %v", base, err)
				continue
			}
			if et.Error != "" {
				continue
			}
			tables++
			var cols []string
			for _, c := range tb.Columns {
				cols = append(cols, c.Name)
			}
			if strings.Join(cols, "\x00") != strings.Join(et.Columns, "\x00") {
				t.Errorf("%s %q: columns %q, want %q", base, name, cols, et.Columns)
				continue
			}
			var want, got []string
			for _, rr := range et.RawRows {
				var vals [][]string
				if err := json.Unmarshal(rr, &vals); err != nil {
					t.Fatalf("%s: %v", jf, err)
				}
				var sb strings.Builder
				for _, v := range vals {
					sb.WriteString(v[0])
					if len(v) > 1 {
						switch v[0] {
						case "i", "t":
							sb.WriteString(v[1])
						default:
							sb.WriteString(v[1])
						}
					}
					sb.WriteByte(0)
				}
				want = append(want, sb.String())
			}
			err = tb.Scan(func(r Row) bool {
				var sb strings.Builder
				for _, v := range r.Values {
					sb.WriteString(tag(v))
					sb.WriteByte(0)
				}
				if et.Rowid {
					sb.WriteString("i" + strconv.FormatInt(r.Rowid, 10) + "\x00")
				}
				got = append(got, sb.String())
				return true
			})
			if err != nil {
				t.Errorf("%s %q: %v", base, name, err)
				continue
			}
			if !et.Rowid {
				sort.Strings(want)
				sort.Strings(got)
			}
			rows += len(got)
			if len(got) != len(want) {
				t.Errorf("%s %q: %d rows, want %d", base, name, len(got), len(want))
				continue
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("%s %q row %d:\n got %q\nwant %q\nschema %v", base, name, i, got[i], want[i], tb.Columns)
					break
				}
			}
			if et.Rowid && len(got) > 0 {
				// Get must agree with the scan.
				var first Row
				tb.Scan(func(r Row) bool { first = r; return false })
				g, ok, err := tb.Get(first.Rowid)
				if err != nil || !ok || fmt.Sprint(g.Values) != fmt.Sprint(first.Values) {
					t.Errorf("%s %q: Get(%d) = %v %v %v", base, name, first.Rowid, g, ok, err)
				}
			}
		}
		for iname, tname := range exp.Indexes {
			ix, err := db.Index(iname)
			if err != nil {
				t.Errorf("%s: %v", base, err)
				continue
			}
			if ix.Table != tname {
				t.Errorf("%s: index %q on %q, want %q", base, iname, ix.Table, tname)
			}
			n := 0
			if err := ix.Scan(func([]any) bool { n++; return true }); err != nil {
				t.Errorf("%s: index %q: %v", base, iname, err)
				continue
			}
			if !ix.Partial {
				et := exp.Tables[tname]
				if len(et.RawRows) != n {
					t.Errorf("%s: index %q has %d entries, table %q has %d rows", base, iname, n, tname, len(et.RawRows))
				}
			}
		}
		db.Close()
	}
	return
}

func TestDiffSQLite(t *testing.T) {
	dir := os.Getenv("SQLITE_DIFF")
	if dir == "" {
		t.Skip("set SQLITE_DIFF to a directory made by testdata/gen/gen.py")
	}
	dbs, tables, rows := compareDir(t, dir, 0)
	t.Logf("%d databases, %d tables, %d rows", dbs, tables, rows)
}
