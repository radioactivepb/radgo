//go:build radui_nodict

package text

import "testing"

// With radui_nodict, layouts use no dictionary.
func TestNoDict(t *testing.T) {
	if lbOptions.Dictionary != nil {
		t.Error("radui_nodict build has a line break dictionary")
	}
}
