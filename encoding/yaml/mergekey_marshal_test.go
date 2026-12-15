package yaml

import (
	"reflect"
	"strings"
	"testing"
)

// A string key "<<" must not be written plain, or it reads back as a
// merge key (#255). A decoded merge key still round-trips as one.
func TestMarshalMergeKeyString(t *testing.T) {
	for _, in := range []map[string]any{
		{"<<": map[string]any{"a": "1"}, "b": "2"},
		{"<<": "<<", "l": []any{"<<"}},
	} {
		out, err := Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var back map[string]any
		if err := Unmarshal(out, &back); err != nil {
			t.Fatalf("Marshal output %q does not parse: %v", out, err)
		}
		if !reflect.DeepEqual(back, in) {
			t.Errorf("%q read back as %#v, want %#v", out, back, in)
		}
	}
	src := "x: &a {a: 1}\ny:\n  <<: *a\n  b: 2\n"
	var n Node
	if err := Unmarshal([]byte(src), &n); err != nil {
		t.Fatal(err)
	}
	out, err := Marshal(&n)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\n  <<: *a\n") {
		t.Errorf("merge key not kept plain: %q", out)
	}
}
