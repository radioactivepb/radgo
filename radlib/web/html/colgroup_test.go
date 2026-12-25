package html

import "testing"

// In a template holding a col, ignored characters do not take the white
// space after them along ("in column group" takes one character at a
// time). The wanted strings are what Chrome makes of the inputs.
func TestColumnGroupKeepsLaterSpace(t *testing.T) {
	for in, want := range map[string]string{
		"<template><col> a b </template>":   "<template><col>   </template>",
		"<template><col>x </template>":      "<template><col> </template>",
		"<template><col>a\nb\tc</template>": "<template><col>\n\t</template>",
	} {
		var got string
		for _, n := range ParseFragment(in, nil) {
			got += OuterHTML(n)
		}
		if got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
