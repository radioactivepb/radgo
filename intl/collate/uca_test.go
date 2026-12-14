package collate

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// UCA_TEST_DIR names a directory with CollationTest_CLDR_*.txt
// (./fetch.sh DIR downloads them; they are too large to keep in the
// repository). Without it the conformance tests skip: they never fall
// back to a fixed shared path such as /tmp/uca, which another user or
// an earlier run may have filled (#172).
func runCollationTest(t *testing.T, name string, s settings) {
	dir := os.Getenv("UCA_TEST_DIR")
	if dir == "" {
		t.Skip("set UCA_TEST_DIR to a directory fetched by fetch.sh")
	}
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	tab := &table{root: getRoot()}
	var prev []rune
	prevLine := ""
	sc := bufio.NewScanner(f)
	n, fails := 0, 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		semi := strings.IndexByte(line, ';')
		var cur []rune
		for _, h := range strings.Fields(line[:semi]) {
			v, _ := strconv.ParseUint(h, 16, 32)
			cur = append(cur, rune(v))
		}
		n++
		if prev != nil {
			if c := tab.compareNFD(&s, nfd(prev), nfd(cur)); c > 0 {
				fails++
				if fails <= 20 {
					t.Errorf("%s > %s", prevLine, line)
				}
			}
		}
		prev, prevLine = cur, line
	}
	if fails > 0 {
		t.Errorf("%d of %d lines out of order", fails, n)
	}
}

func TestCollationTestNonIgnorable(t *testing.T) {
	s := defaultSettings(getRoot())
	s.strength = Identical
	runCollationTest(t, "CollationTest_CLDR_NON_IGNORABLE.txt", s)
}

func TestCollationTestShifted(t *testing.T) {
	s := defaultSettings(getRoot())
	s.strength = Identical
	s.shifted = true
	runCollationTest(t, "CollationTest_CLDR_SHIFTED.txt", s)
}
