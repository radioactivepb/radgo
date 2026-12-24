package dxf

import (
	"strings"
	"testing"
)

// A hatch edge whose angles are too far apart to subtract.
func TestExpandHatchHugeAngles(t *testing.T) {
	in := strings.Fields("0 SECTION 2 ENTITIES 0 HATCH 70 1 91 1 92 1 93 1 72 2 10 0 20 0 40 1 50 1e308 51 -1e308 73 1 97 0 0 ENDSEC 0 EOF")
	if _, err := Read(strings.NewReader(strings.Join(in, "\n")+"\n"), &ReadOptions{Expand: true}); err != nil {
		t.Error(err)
	}
}
