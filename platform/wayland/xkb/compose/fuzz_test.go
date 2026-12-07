package compose

import (
	"strings"
	"testing"
)

// FuzzParse parses a random Compose table and feeds key sequences through
// it. Includes are not followed here (they would read real files).
func FuzzParse(f *testing.F) {
	f.Add(sample)
	f.Add("<dead_acute> <e> : \"é\" eacute\n<Multi_key> <a> <e> : \"æ\"\n")
	f.Add("<a> : \"\\x41\\101\\\"\"\n<b> <c> : X\n")
	f.Add("include \"%L\"\n<<>>:\"")
	f.Fuzz(func(t *testing.T, table string) {
		if strings.Contains(table, "include") {
			return
		}
		tbl := &Table{}
		if err := tbl.Parse(strings.NewReader(table)); err != nil {
			return
		}
		s := tbl.NewState()
		for _, name := range []string{"dead_acute", "e", "Multi_key", "a", "e", "b", "c", "less", "3"} {
			s.Feed(sym(name))
		}
		s.Active()
		s.Reset()
	})
}
