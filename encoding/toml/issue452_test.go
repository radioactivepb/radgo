package toml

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

type issue452R []issue452R

// TestIssue452DeepPathLinear checks that the key path costs O(1) a node in
// typed decoding: it was copied at every node, so 62 KB of nested arrays
// allocated 484 MiB.
func TestIssue452DeepPathLinear(t *testing.T) {
	const depth = 990
	src := "x = " + strings.Repeat("[", depth) + strings.Repeat("[],", 20000) + "[]" + strings.Repeat("]", depth) + "\n"
	var v struct{ X issue452R }
	var err error
	if mib := allocMiB(func() { err = Unmarshal([]byte(src), &v) }); mib > 64 {
		t.Errorf("Unmarshal: %d bytes of nested TOML allocated %d MiB", len(src), mib)
	}
	if err != nil {
		t.Fatal(err)
	}
	var w struct{ X issue452R }
	if mib := allocMiB(func() { _, err = NewDecoder(strings.NewReader(src)).DecodeMetadata(&w) }); mib > 128 {
		t.Errorf("DecodeMetadata: %d bytes of nested TOML allocated %d MiB", len(src), mib)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestIssue452ErrorPath checks the key path of errors: quoted as before,
// still located, and a very long path cut at the front.
func TestIssue452ErrorPath(t *testing.T) {
	var de *DecodeError
	var v struct {
		A map[string][]int `toml:"a"`
	}
	err := Unmarshal([]byte("[a]\n\"b c\" = [1, \"x\"]\n"), &v)
	if !errors.As(err, &de) || de.Key != `a."b c".1` || de.Line != 2 {
		t.Fatalf("err = %v, want key a.\"b c\".1 on line 2", err)
	}
	const depth = 900
	src := "x = " + strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth) + "\n"
	var w struct{ X issue452R }
	err = Unmarshal([]byte(src), &w)
	if !errors.As(err, &de) {
		t.Fatalf("err = %v, want a DecodeError", err)
	}
	if len(de.Key) > maxPathText+16 || !strings.HasPrefix(de.Key, "...") || !strings.HasSuffix(de.Key, ".0") {
		t.Fatalf("key of %d bytes: %.40q", len(de.Key), de.Key)
	}
	if de.Line != 1 || de.Column == 0 {
		t.Fatalf("position %d:%d, want line 1", de.Line, de.Column)
	}
}
