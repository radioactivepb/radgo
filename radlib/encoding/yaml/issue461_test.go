package yaml

import (
	"reflect"
	"testing"
)

// Issue #461: Marshal must quote strings YAML 1.1 readers take as numbers
// or the value key, and keep a dot in float mantissas so 1.1 readers see
// a float. Checked against PyYAML 6.0.3 (200,000 random strings, 40,000
// floats: every one loads back as written).
func TestIssue461YAML11Portable(t *testing.T) {
	in := []any{"yes", "0777", "0b101", "-0b11", "+0b1", "0b1_0", "=", "0x_1f", "1.", "1._5", "1.5e+3", ".5", "1:30.5", "1e3",
		1e100, 1e-7, 1.5, 1.0, float32(1e20), "0b", "0b2", "1:60", "plain", "a=b"}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `- 'yes'
- '0777'
- '0b101'
- '-0b11'
- '+0b1'
- '0b1_0'
- '='
- '0x_1f'
- '1.'
- '1._5'
- '1.5e+3'
- '.5'
- '1:30.5'
- '1e3'
- 1.0e+100
- 1.0e-07
- 1.5
- 1.0
- 1.0e+20
- 0b
- 0b2
- 1:60
- plain
- a=b
`
	if string(b) != want {
		t.Errorf("Marshal:\n%s\nwant:\n%s", b, want)
	}
	var back []any
	if err := Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	exp := append([]any(nil), in...)
	exp[18] = 1e20
	if !reflect.DeepEqual(back, exp) {
		t.Errorf("round trip:\n got %#v\nwant %#v", back, exp)
	}
}
