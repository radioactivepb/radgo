package packing

import (
	"slices"
	"strings"
	"testing"
)

func TestList(t *testing.T) {
	var l List
	if got := l.Summary(); got != "Nothing to pack yet" {
		t.Errorf("empty: %q", got)
	}
	if l.Add(" \t") || !l.Add("  Wool \n socks ") || !l.Add("Map") || !l.Add("Torch") {
		t.Fatalf("Add: %+v", l.Items)
	}
	l.Items[1].Packed = true
	if got := l.Summary(); got != "1 of 3 packed" {
		t.Errorf("summary %q", got)
	}
	if l.Rename(3, "x") || l.Rename(0, "  ") || !l.Rename(2, "Head torch") {
		t.Fatalf("Rename: %+v", l.Items)
	}
	l.Remove(-1)
	l.Remove(3)
	l.RemovePacked()
	want := []Item{{Name: "Wool socks"}, {Name: "Head torch"}}
	if !slices.Equal(l.Items, want) {
		t.Fatalf("items %+v", l.Items)
	}
	l.Remove(0)
	if len(l.Items) != 1 {
		t.Fatalf("items %+v", l.Items)
	}
}

func TestFile(t *testing.T) {
	l := List{Items: []Item{{Name: "Socks"}, {Name: "Passport [old]", Packed: true}}}
	var b strings.Builder
	if err := l.Write(&b); err != nil {
		t.Fatal(err)
	}
	if want := "[ ] Socks\n[x] Passport [old]\n"; b.String() != want {
		t.Fatalf("wrote %q", b.String())
	}
	got, err := Read(strings.NewReader("\r\n" + strings.ReplaceAll(b.String(), "\n", "\r\n")))
	if err != nil || !slices.Equal(got.Items, l.Items) {
		t.Fatalf("read %+v, %v", got.Items, err)
	}
	for _, bad := range []string{"Socks\n", "[ ]  \n", "[x] caf\xe9\n", "[ ] " + strings.Repeat("a", 70_000)} {
		if got, err := Read(strings.NewReader(bad)); err == nil {
			t.Errorf("%.20q: read %+v", bad, got.Items)
		}
	}
}
