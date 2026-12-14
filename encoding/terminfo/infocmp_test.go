package terminfo

import (
	"bufio"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestInfocmp compares Parse with ncurses' infocmp on every entry under
// $TERMINFO_INFOCMP_DIR (for example /usr/share/terminfo). It runs only
// when that variable is set and infocmp is installed. Without a table of
// standard capability names it compares the number of capabilities of
// each kind that are set, the numbers this package names, and the
// extended capabilities by name.
func TestInfocmp(t *testing.T) {
	dir := os.Getenv("TERMINFO_INFOCMP_DIR")
	if dir == "" {
		t.Skip("TERMINFO_INFOCMP_DIR not set")
	}
	infocmp, err := exec.LookPath("infocmp")
	if err != nil {
		t.Skip("no infocmp")
	}
	n := 0
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		n++
		e, err := Parse(b)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		cmd := exec.Command(infocmp, "-x", "-1", "-q", "-A", filepath.Dir(filepath.Dir(path)), filepath.Base(path))
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "TERMINFO=", "TERMINFO_DIRS=")
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%s: infocmp: %v", path, err)
			return nil
		}
		compareInfocmp(t, path, e, string(out))
		return nil
	})
	if n == 0 {
		t.Fatalf("no entries under %s", dir)
	}
	t.Logf("%d entries", n)
}

func compareInfocmp(t *testing.T, path string, e *Entry, out string) {
	var bools, nums, strs int
	ref := map[string]string{} // name to "#n", "=..." or "" for booleans
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "\t") {
			continue
		}
		c := strings.TrimSuffix(strings.TrimPrefix(line, "\t"), ",")
		switch i := strings.IndexAny(c, "#=@"); {
		case i < 0:
			bools++
			ref[c] = ""
		case c[i] == '#':
			nums++
			ref[c[:i]] = c[i:]
		case c[i] == '=':
			strs++
			ref[c[:i]] = c[i:]
		}
	}
	var gotBools, gotNums, gotStrs int
	for _, v := range e.Bools {
		if v {
			gotBools++
		}
	}
	for _, v := range e.Nums {
		if v >= 0 {
			gotNums++
		}
	}
	gotStrs = len(e.Strings)
	gotBools += len(e.ExtBools)
	gotNums += len(e.ExtNums)
	gotStrs += len(e.ExtStrings)
	if gotBools != bools || gotNums != nums || gotStrs != strs {
		t.Errorf("%s: %d/%d/%d booleans/numbers/strings, infocmp %d/%d/%d", path, gotBools, gotNums, gotStrs, bools, nums, strs)
	}
	for name, i := range map[string]int{"cols": NumColumns, "it": NumInitTabs, "lines": NumLines, "colors": NumMaxColors, "pairs": NumMaxPairs} {
		want, ok := ref[name]
		var got int32 = -1
		if i < len(e.Nums) {
			got = e.Nums[i]
		}
		if ok != (got >= 0) || ok && parseNum(want[1:]) != got {
			t.Errorf("%s: %s = %d, infocmp %q", path, name, got, want)
		}
	}
	for name, i := range map[string]int{"am": BoolAutoRightMargin, "bce": BoolBackColorErase} {
		_, ok := ref[name]
		if got := i < len(e.Bools) && e.Bools[i]; got != ok {
			t.Errorf("%s: %s = %v, infocmp %v", path, name, got, ok)
		}
	}
	if _, ok := ref["clear"]; ok != hasKey(e.Strings, StrClearScreen) {
		t.Errorf("%s: clear present %v, infocmp %v", path, !ok, ok)
	}
	for name := range e.ExtBools {
		if v, ok := ref[name]; !ok || v != "" {
			t.Errorf("%s: extended boolean %s, infocmp %q (present %v)", path, name, v, ok)
		}
	}
	for name, n := range e.ExtNums {
		if v, ok := ref[name]; !ok || !strings.HasPrefix(v, "#") || parseNum(v[1:]) != n {
			t.Errorf("%s: extended number %s = %d, infocmp %q", path, name, n, v)
		}
	}
	for name := range e.ExtStrings {
		if v, ok := ref[name]; !ok || !strings.HasPrefix(v, "=") {
			t.Errorf("%s: extended string %s, infocmp %q (present %v)", path, name, v, ok)
		}
	}
}

func hasKey(m map[int]string, k int) bool { _, ok := m[k]; return ok }

func parseNum(s string) int32 {
	n, err := strconv.ParseInt(s, 0, 32)
	if err != nil {
		return -100
	}
	return int32(n)
}
