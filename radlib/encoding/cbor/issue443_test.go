package cbor

import (
	"strings"
	"testing"
)

type issue443inner struct{ X int }

type Issue443Outer struct {
	*issue443inner
	Y int
}

type Issue443Array struct {
	_ struct{} `cbor:",toarray"`
	*issue443inner
	Y int
}

// TestIssue443EmbeddedUnexportedPtr checks that a field promoted through a
// nil embedded pointer to an unexported struct type is an error, not a
// panic, and that it decodes when the pointer is already set.
func TestIssue443EmbeddedUnexportedPtr(t *testing.T) {
	var o Issue443Outer
	err := Unmarshal([]byte{0xa1, 0x61, 'X', 0x01}, &o)
	if err == nil || !strings.Contains(err.Error(), "embedded pointer to unexported struct: cbor.issue443inner") {
		t.Fatalf("err = %v", err)
	}
	var a Issue443Array
	if err := Unmarshal([]byte{0x82, 0x01, 0x02}, &a); err == nil {
		t.Fatal("toarray: no error")
	}
	// Fields outside the embedded struct still decode.
	o = Issue443Outer{}
	if err := Unmarshal([]byte{0xa1, 0x61, 'Y', 0x02}, &o); err != nil || o.Y != 2 {
		t.Fatalf("Y: %+v, %v", o, err)
	}
	o = Issue443Outer{issue443inner: &issue443inner{}}
	if err := Unmarshal([]byte{0xa1, 0x61, 'X', 0x01}, &o); err != nil || o.X != 1 {
		t.Fatalf("set pointer: %+v, %v", o, err)
	}
}
