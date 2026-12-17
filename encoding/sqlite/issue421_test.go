package sqlite

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Issue #421: parseCreateTable looked up every part of a table PRIMARY
// KEY constraint by walking all columns, so a schema row of n columns and
// n key parts cost n*n comparisons, and Open parses every table's SQL.
func TestIssue421PrimaryKeyLookupLinear(t *testing.T) {
	testutil.CheckGrowth(t, 16000, 128000, 1.5, func(n int) func() {
		sql := "CREATE TABLE t(" + strings.Repeat("a,", n) + "PRIMARY KEY(" + strings.Repeat("a,", n-1) + "a))"
		return func() {
			if _, err := parseCreateTable(sql); err != nil {
				t.Fatal(err)
			}
		}
	})
	// Sibling: many distinct columns, each named once in the key.
	testutil.CheckGrowth(t, 16000, 128000, 1.5, func(n int) func() {
		var cols, key []string
		for i := range n {
			c := "c" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + strings.Repeat("y", i/26%9)
			cols = append(cols, c)
			key = append(key, c)
		}
		sql := "CREATE TABLE t(" + strings.Join(cols, ",") + ",PRIMARY KEY(" + strings.Join(key, ",") + ")) WITHOUT ROWID"
		return func() {
			td, err := parseCreateTable(sql)
			if err != nil {
				t.Fatal(err)
			}
			(&Table{Columns: td.cols, WithoutRowid: true}).setup(td)
		}
	})
}

// The lookup finds what the walk found: names compare as
// strings.EqualFold does, and the last column of a name wins.
func TestIssue421PrimaryKeyLookupSame(t *testing.T) {
	for _, tc := range []struct {
		sql  string
		want []int // nil: an error
	}{
		{"CREATE TABLE t(a, b, c, PRIMARY KEY(c, a))", []int{2, 0}},
		{"CREATE TABLE t(Abc, b, PRIMARY KEY(aBC))", []int{0}},
		{"CREATE TABLE t(a, b, A, PRIMARY KEY(a))", []int{2}},
		{"CREATE TABLE t(a, PRIMARY KEY(a, a))", []int{0, 0}},
		{`CREATE TABLE t("Straße", "É", k, PRIMARY KEY("é", "strasse"))`, nil},
		{`CREATE TABLE t("Straße", "É", k, PRIMARY KEY("é", "STRAßE", "` + "\u212a" + `"))`, []int{1, 0, 2}},
		{`CREATE TABLE t("ſ", PRIMARY KEY(S))`, []int{0}},
		{"CREATE TABLE t(a, b, PRIMARY KEY(c))", nil},
		{"CREATE TABLE t(a, PRIMARY KEY(b), b)", nil}, // only columns before the constraint
	} {
		td, err := parseCreateTable(tc.sql)
		if tc.want == nil {
			if err == nil {
				t.Errorf("%s: no error, pk = %v", tc.sql, td.pk)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.sql, err)
			continue
		}
		if len(td.pk) != len(tc.want) {
			t.Errorf("%s: pk = %v, want %v", tc.sql, td.pk, tc.want)
			continue
		}
		for i := range tc.want {
			if td.pk[i] != tc.want[i] {
				t.Errorf("%s: pk = %v, want %v", tc.sql, td.pk, tc.want)
				break
			}
		}
	}
	// foldKey agrees with strings.EqualFold on every pair.
	names := []string{"a", "A", "k", "K", "\u212a", "s", "S", "ſ", "é", "É", "ß", "ss", "σ", "ς", "Σ", "i", "I", "İ", "ı", "\xff", "\xfe", "a\xff", "A\xfe", "ǅ", "ǆ", "Ǆ", ""}
	for _, x := range names {
		for _, y := range names {
			if got, want := foldKey(x) == foldKey(y), strings.EqualFold(x, y); got != want {
				t.Errorf("foldKey(%q) == foldKey(%q) is %v, EqualFold is %v", x, y, got, want)
			}
		}
	}
}
