package yaml

import "testing"

type issue442Cfg struct{ A int }

// TestIssue442NullIntoAnyHoldingPointer checks that null into an
// interface{} holding a non-nil pointer sets the interface to nil instead
// of panicking, and that other values still decode through the pointer.
func TestIssue442NullIntoAnyHoldingPointer(t *testing.T) {
	for _, src := range []string{"data:\n", "data: ~\n", "data: null\n"} {
		var v struct{ Data any }
		v.Data = &issue442Cfg{A: 1}
		if err := Unmarshal([]byte(src), &v); err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		if v.Data != nil {
			t.Errorf("%q: Data = %#v, want nil", src, v.Data)
		}
	}
	c := &issue442Cfg{}
	v := struct{ Data any }{c}
	if err := Unmarshal([]byte("data: {a: 2}\n"), &v); err != nil {
		t.Fatal(err)
	}
	if v.Data != c || c.A != 2 {
		t.Errorf("Data = %#v, want the same pointer with A = 2", v.Data)
	}
}
