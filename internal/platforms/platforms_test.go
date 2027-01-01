package platforms

import (
	"os"
	"strings"
	"testing"
)

// SUPPORT.md has one table row per pair, and it says "compile only" for
// exactly the pairs no test runs on.
func TestSupportDoc(t *testing.T) {
	b, err := os.ReadFile("../../SUPPORT.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			continue
		}
		if name := strings.Trim(cells[1], " `\r"); strings.Contains(name, "/") && name != "GOOS/GOARCH" {
			if _, dup := rows[name]; dup {
				t.Errorf("two rows for %s", name)
			}
			rows[name] = strings.TrimSpace(cells[2])
		}
	}
	for _, p := range All {
		level, ok := rows[p.String()]
		if !ok {
			t.Errorf("SUPPORT.md has no row for %s", p)
			continue
		}
		if compileOnly := strings.HasPrefix(level, "Compile only"); compileOnly == p.Tested {
			t.Errorf("SUPPORT.md row %s says %q, but Tested is %v", p, level, p.Tested)
		}
		delete(rows, p.String())
	}
	for name := range rows {
		t.Errorf("SUPPORT.md has a row for %s, which is not in All", name)
	}
}
