package main

import (
	"slices"
	"strings"
	"testing"
)

func TestViews(t *testing.T) {
	s, err := parse(t.Context(), "x.tsv", strings.NewReader("\ufeffName\tQty\nLondon\t10\nOslo\t2\nLondon\t1\n"))
	if err != nil || s.header[0] != "Name" {
		t.Fatal(err)
	}
	if !slices.Equal(s.view(t.Context(), "", 1, true), []int{2, 1, 0}) {
		t.Fatal("numeric order")
	}
	if !slices.Equal(s.view(t.Context(), "LONDON", 1, false), []int{0, 2}) {
		t.Fatal("filter")
	}
	if !slices.Equal(s.view(t.Context(), "", 0, true), []int{0, 2, 1}) {
		t.Fatal("stable order")
	}
}
func TestParse(t *testing.T) {
	for _, bad := range []string{"", "a,b\n1", "a\n\xff", "a\n\x00"} {
		if _, err := parse(t.Context(), "test.csv", strings.NewReader(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	s, err := parse(t.Context(), "test.csv", strings.NewReader("a,b\n1,\"two,\nthree\""))
	if err != nil || s.rows[0][1] != "two,\nthree" {
		t.Fatal(err)
	}
}
