package cbor

import (
	"errors"
	"fmt"
	"testing"
)

type issue445S struct{ A int }

func (p *issue445S) String() string { return fmt.Sprint(p.A) }

// TestIssue445TypedNilInIface checks that a non-empty interface field
// holding a typed nil pointer gives a type error instead of a panic, the
// rest of the struct still decodes, and a non-nil pointer is decoded into.
func TestIssue445TypedNilInIface(t *testing.T) {
	var v struct {
		F fmt.Stringer
		G int
	}
	v.F = (*issue445S)(nil)
	// {"F": {}, "G": 2}
	err := Unmarshal([]byte{0xa2, 0x61, 'F', 0xa0, 0x61, 'G', 0x02}, &v)
	var ute *UnmarshalTypeError
	if !errors.As(err, &ute) || ute.Field != "F" {
		t.Fatalf("err = %v, want an UnmarshalTypeError for F", err)
	}
	if v.G != 2 || v.F != (*issue445S)(nil) {
		t.Errorf("v = %+v", v)
	}
	p := &issue445S{}
	v.F = p
	// {"F": {"A": 3}}
	if err := Unmarshal([]byte{0xa1, 0x61, 'F', 0xa1, 0x61, 'A', 0x03}, &v); err != nil || p.A != 3 {
		t.Fatalf("non-nil pointer: A = %d, %v", p.A, err)
	}
}
