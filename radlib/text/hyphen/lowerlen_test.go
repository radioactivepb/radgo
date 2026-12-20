package hyphen

import "testing"

// #401: a pattern letter whose lowercase has a different UTF-8 length
// (U+212A KELVIN SIGN lowers to "k") panics ParsePatterns and ParseTeX.
func TestParsePatternsCaseChangesLength(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func() error
	}{
		{"ParsePatterns", func() error { _, err := ParsePatterns("1\u212a2", "", 0, 0); return err }},
		{"ParseTeX", func() error { _, err := ParseTeX([]byte("\\patterns{a1\u212a}")); return err }},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s panicked: %v", c.name, r)
				}
			}()
			if err := c.run(); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}()
	}
}
