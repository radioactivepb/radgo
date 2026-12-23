package glob_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/text/glob"
)

// A negative limit means no limit (#220).
func TestNegativeLimits(t *testing.T) {
	long := strings.Repeat("a", glob.DefaultMaxPatternLength+1)
	wide := strings.Repeat("{a,b}", 11) // 2048 alternatives
	deep := strings.Repeat("{a,", glob.DefaultMaxBraceDepth+1) + "b" + strings.Repeat("}", glob.DefaultMaxBraceDepth+1)
	o := &glob.Options{MaxPatternLength: -1, MaxBraceExpansions: -1, MaxBraceDepth: -1}
	for _, p := range []string{long, wide, deep} {
		if _, err := glob.Compile(p, nil); !errors.Is(err, glob.ErrTooLarge) {
			t.Errorf("%.20q... with the defaults: %v", p, err)
		}
		if _, err := glob.Compile(p, o); err != nil {
			t.Errorf("%.20q... with no limits: %v", p, err)
		}
	}
}

// A negative ignore-file limit means no limit (#220).
func TestNegativeIgnoreLimits(t *testing.T) {
	none := &glob.IgnoreOptions{MaxFileSize: -1, MaxRules: -1, MaxTotalRuleBytes: -1, MaxFiles: -1, MaxPatternLength: -1}
	// One file over the size, rule count, total and rule length limits.
	var b strings.Builder
	for i := range glob.DefaultMaxRules + 1 {
		b.WriteString("file-number-" + strconv.Itoa(i) + "\n")
	}
	b.WriteString(strings.Repeat("x", glob.DefaultMaxPatternLength+1) + "\n")
	fsys := fstest.MapFS{".gitignore": {Data: []byte(b.String())}}
	for i := range glob.DefaultMaxIgnoreFiles {
		fsys["d"+strconv.Itoa(i)+"/.gitignore"] = &fstest.MapFile{Data: []byte("y\n")}
	}
	if b.Len() <= glob.DefaultMaxIgnoreFileSize {
		t.Fatal("test file too small")
	}
	ig := glob.NewIgnore(none)
	if err := ig.AddFS(fsys); err != nil {
		t.Fatal(err)
	}
	if !ig.Match("file-number-7", false) || !ig.Match("d1/y", false) {
		t.Error("rules were not read")
	}
	if err := glob.NewIgnore(none).AddFile("", "big", []byte(b.String())); err != nil {
		t.Errorf("AddFile: %v", err)
	}
}
