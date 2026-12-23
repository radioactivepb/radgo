package linkify

import "testing"

func TestDefaultSchemesIsACopy(t *testing.T) {
	s := DefaultSchemes()
	s[0] = "gopher"
	if got := DefaultSchemes()[0]; got != "http" {
		t.Errorf("DefaultSchemes()[0] = %q after a caller's write, want http", got)
	}
	for _, o := range []*Options{nil, {GFM: true}} {
		if len(Find("http://example.com", o)) != 1 {
			t.Errorf("Find(%+v) no longer links http", o)
		}
	}
}
