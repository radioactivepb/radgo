package dxf

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Options is an alias of WriteOptions, so old callers keep compiling and
// get the same behaviour.
func TestOptionsAlias(t *testing.T) {
	var old *Options = &WriteOptions{Version: R2000}
	var a, b bytes.Buffer
	if err := Write(&a, &drawing.Drawing{}, old); err != nil {
		t.Fatal(err)
	}
	if err := Write(&b, &drawing.Drawing{}, &WriteOptions{Version: R2000}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("Options and WriteOptions wrote different files")
	}
}
