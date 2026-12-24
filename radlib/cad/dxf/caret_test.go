package dxf_test

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// In a DXF file ^ and the character after it are one control character
// (^J is a line feed), and "^ " is the character ^ itself (DXF reference,
// "ASCII control characters"). A text with a ^ must be written that way, and
// read back as it was.
func TestCaret(t *testing.T) {
	for _, value := range []string{"A^B", "10^3", "^", "x^ y", "^^"} {
		d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: value}}}
		var b bytes.Buffer
		if err := dxf.Write(&b, d, nil); err != nil {
			t.Fatal(err)
		}
		if want := "\n" + strings.ReplaceAll(value, "^", "^ ") + "\n"; !strings.Contains(strings.ReplaceAll(b.String(), "\r\n", "\n"), want) {
			t.Errorf("%q: the file has no line %q", value, want)
		}
		got, err := dxf.Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		if v := got.Entities[0].(*drawing.Text).Value; v != value {
			t.Errorf("%q: read back as %q", value, v)
		}
	}
}
