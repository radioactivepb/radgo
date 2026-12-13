//go:build unix || windows

package fswatch

import (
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
