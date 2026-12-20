package yaml

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

// allocMiB returns the MiB allocated while f runs.
func allocMiB(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return (b.TotalAlloc - a.TotalAlloc) >> 20
}

// TestIssue440DeepPathLinear checks that the key path costs O(1) a node:
// it was copied at every node, so deep nesting cost depth x nodes and
// aliases multiplied that (26 KB of YAML allocated 24 GiB).
func TestIssue440DeepPathLinear(t *testing.T) {
	const depth = 990
	nest := func(leaves int) string {
		return strings.Repeat("[", depth-2) + strings.Repeat("1,", leaves) + "1" + strings.Repeat("]", depth-2)
	}
	// Plain nesting: 20,000 leaves at depth 990 copied about 300 MB of
	// path before.
	src := "a: " + nest(20000) + "\n"
	var v any
	var err error
	if mib := allocMiB(func() { err = Unmarshal([]byte(src), &v) }); mib > 64 {
		t.Errorf("%d bytes of nested YAML allocated %d MiB", len(src), mib)
	}
	if err != nil {
		t.Fatal(err)
	}
	// Through aliases: 800 copies of a deep sequence (about a million
	// visits, inside the alias budget).
	src = "a: &a " + nest(200) + "\nb: [" + strings.Repeat("*a,", 799) + "*a]\n"
	v = nil
	if mib := allocMiB(func() { err = Unmarshal([]byte(src), &v) }); mib > 256 {
		t.Errorf("%d bytes of aliased YAML allocated %d MiB", len(src), mib)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestIssue440ErrorPath checks the key path text of errors: built from the
// linked path, empty keys kept, and a very long path cut at the front.
func TestIssue440ErrorPath(t *testing.T) {
	var de *DecodeError
	var v struct{ A map[string][]int }
	err := Unmarshal([]byte("a:\n  \"\": [1, x]\n"), &v)
	if !errors.As(err, &de) || de.Key != "a..1" {
		t.Fatalf("err = %v, want key a..1", err)
	}
	const depth = 900
	src := strings.Repeat("[", depth) + "x" + strings.Repeat("]", depth)
	var deep [][][][]int
	err = Unmarshal([]byte(src), &deep)
	if !errors.As(err, &de) || de.Key != "0.0.0.0" {
		t.Fatalf("err = %v, want key 0.0.0.0", err)
	}
	// A path of 900 steps is cut to its last steps.
	src = "k: " + src
	var m map[string]any
	if err := Unmarshal([]byte(strings.Replace(src, "x", "{a: 1, a: 2}", 1)), &m); errors.As(err, &de) {
		if len(de.Key) > maxPathText+16 || !strings.HasPrefix(de.Key, "...") || !strings.HasSuffix(de.Key, ".0") {
			t.Fatalf("key of %d bytes: %.40q", len(de.Key), de.Key)
		}
	} else {
		t.Fatalf("err = %v, want a DecodeError", err)
	}
}
