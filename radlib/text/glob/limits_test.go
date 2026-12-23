package glob_test

import (
	"errors"
	"math"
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

// A negative MaxBraceDepth stops at 1,000 levels: the parser recurses.
func TestNegativeBraceDepthCap(t *testing.T) {
	o := &glob.Options{MaxPatternLength: -1, MaxBraceExpansions: -1, MaxBraceDepth: -1}
	for _, br := range [][2]string{{"{", "}"}, {"{a,", "}"}} {
		nest := func(n int) string { return strings.Repeat(br[0], n) + "b" + strings.Repeat(br[1], n) }
		if _, err := glob.Compile(nest(1000), o); err != nil {
			t.Errorf("%q at depth 1000: %v", br[0], err)
		}
		if _, err := glob.Compile(nest(1001), o); !errors.Is(err, glob.ErrTooLarge) {
			t.Errorf("%q at depth 1001: %v", br[0], err)
		}
	}
	// This overflowed the stack, which cannot be recovered.
	if _, err := glob.Compile(strings.Repeat("{a,", 6_000_000), o); !errors.Is(err, glob.ErrTooLarge) {
		t.Errorf("6,000,000 open braces: %v", err)
	}
}

// A negative MaxBraceExpansions stops at MaxInt32, on 32-bit platforms too.
func TestNegativeBraceExpansionsCeiling(t *testing.T) {
	for _, max := range []int{-1, math.MaxInt32} {
		o := &glob.Options{MaxBraceExpansions: max}
		if _, err := glob.Compile(strings.Repeat("{a,b}", 30), o); err != nil {
			t.Errorf("%d: 2^30 expansions: %v", max, err)
		}
		p := strings.Repeat("{a,b}", 31)
		if _, err := glob.Compile(p, o); !errors.Is(err, glob.ErrTooLarge) {
			t.Errorf("%d: Compile with 2^31 expansions: %v", max, err)
		}
		// Only if Compile refused it: Expand would exhaust memory.
		if !t.Failed() {
			if _, err := glob.Expand(p, o); !errors.Is(err, glob.ErrTooLarge) {
				t.Errorf("%d: Expand with 2^31 expansions: %v", max, err)
			}
		}
	}
}
