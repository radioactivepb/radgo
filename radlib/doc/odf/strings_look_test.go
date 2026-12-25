package odf

import (
	"reflect"
	"testing"
)

// Coloured cells without content are in Rows, not in Strings.
func TestStringsWithoutEmptyLooks(t *testing.T) {
	red := &CellStyle{}
	s := Sheet{Rows: [][]Cell{
		{{Style: red}, {Text: "x", Type: "string", Value: "x"}, {Style: red}, {Style: red}},
		{{Style: red}},
		{{Text: "y", Type: "string", Value: "y", Style: red}},
		{{Style: red}, {Style: red}},
	}}
	want := [][]string{{"", "x"}, nil, {"y"}}
	if got := s.Strings(); !reflect.DeepEqual(got, want) {
		t.Errorf("Strings = %q, want %q", got, want)
	}
}
