package tray

import "testing"

func TestPlainLabel(t *testing.T) {
	for in, want := range map[string]string{
		"_Open": "Open", "my__file": "my_file", "a__b_": "a_b", "_": "",
		"___x": "_x", "plain": "plain", "": "", "&Q": "&Q",
	} {
		if got := plainLabel(in); got != want {
			t.Errorf("plainLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
