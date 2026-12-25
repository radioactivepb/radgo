//go:build unix || windows

package fswatch

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestDiff needs real file identities, which only unix and Windows have
// (see fileid_other.go), so it does not build elsewhere.
func TestDiff(t *testing.T) {
	id := func(n uint64) fileID { return fileID{1, n} }
	old := map[string]entry{
		"same":    {size: 1, mtime: 1, id: id(1)},
		"written": {size: 1, mtime: 1, id: id(2)},
		"grown":   {size: 1, mtime: 1, id: id(3)},
		"chmod":   {size: 1, mtime: 1, id: id(4), mode: 0o644},
		"gone":    {size: 1, mtime: 1, id: id(5)},
		"moved":   {size: 1, mtime: 1, id: id(6)},
		"swapped": {size: 1, mtime: 1, id: id(7)},
	}
	cur := map[string]entry{
		"same":      {size: 1, mtime: 1, id: id(1)},
		"written":   {size: 1, mtime: 2, id: id(2)},
		"grown":     {size: 9, mtime: 1, id: id(3)},
		"chmod":     {size: 1, mtime: 1, id: id(4), mode: 0o600},
		"new":       {size: 1, mtime: 1, id: id(9)},
		"moved.new": {size: 1, mtime: 1, id: id(6)},
		"swapped":   {size: 1, mtime: 1, id: id(8)},
	}
	var got []string
	for _, e := range diff(old, cur) {
		got = append(got, e.String())
	}
	want := []string{
		"RENAME moved", "REMOVE gone", "REMOVE swapped",
		"CHMOD chmod", "WRITE grown", "WRITE written",
		"CREATE new", "CREATE moved.new (from moved)", "CREATE swapped",
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestScanCutByRename checks that a scan which a rename ran into is made
// again, so that the rename is reported as one, and that a hard link does
// not cause more scans than its first.
func TestScanCutByRename(t *testing.T) {
	id := func(n uint64) entry { return entry{size: 1, mtime: 1, id: fileID{1, n}} }
	type scan struct {
		m        map[string]entry
		vanished bool
	}
	old := map[string]entry{"b": id(1), "c": id(2)}
	after := scan{m: map[string]entry{"c": id(1)}}
	link := scan{m: map[string]entry{"b": id(1), "c": id(2), "d": id(1)}}
	for _, tc := range []struct {
		name  string
		old   map[string]entry
		scans []scan
		want  string
	}{
		{"old name read before, new name after", old, []scan{{m: map[string]entry{"b": id(1), "c": id(1)}}, after}, "RENAME b, CREATE c (from b), REMOVE c"},
		{"new name read before, old name after", old, []scan{{m: map[string]entry{"c": id(2)}, vanished: true}, after}, "RENAME b, CREATE c (from b), REMOVE c"},
		{"nothing changed", old, []scan{{m: old}}, ""},
		{"removed", old, []scan{{m: map[string]entry{"b": id(1)}}}, "REMOVE c"},
		{"new hard link", old, []scan{link, link, link}, "CREATE d"},
		{"known hard link", link.m, []scan{link}, ""},
		{"always changing", old, []scan{{m: old, vanished: true}, {m: old, vanished: true}, after}, "RENAME b, CREATE c (from b), REMOVE c"},
		{"first scan", nil, []scan{link}, "CREATE b, CREATE c, CREATE d"},
		{"first scan cut", nil, []scan{{m: old, vanished: true}, after}, "CREATE c"},
	} {
		n := 0
		cur, err := wholeScan(tc.old, func() (map[string]entry, bool, error) {
			if n == len(tc.scans) {
				t.Fatalf("%s: more than %d scans", tc.name, n)
			}
			n++
			return tc.scans[n-1].m, tc.scans[n-1].vanished, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if n != len(tc.scans) {
			t.Errorf("%s: %d scans, want %d", tc.name, n, len(tc.scans))
		}
		var got []string
		for _, e := range diff(tc.old, cur) {
			got = append(got, e.String())
		}
		want := strings.Split(tc.want, ", ")
		if tc.want == "" {
			want = nil
		}
		sort.Strings(got)
		sort.Strings(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", tc.name, got, want)
		}
	}
}
