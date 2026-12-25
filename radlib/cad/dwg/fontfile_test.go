package dwg

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Styles of .ttc and .otf fonts name their family as those of .ttf fonts
// do, so that AutoCAD finds the face.
func TestTrueTypeStyles(t *testing.T) {
	for _, tt := range []struct{ file, family, want string }{
		{"simsun.ttc", "SimSun", "SimSun"},
		{"MSGOTHIC.TTC", "", "MSGOTHIC"},
		{"face.otf", "", "face"},
		{"ARIAL.TTF", "", "ARIAL"},
		{"txt.shx", "Txt", ""},
	} {
		d := &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "S", FontFile: tt.file, Family: tt.family, Bold: true}}}
		var b bytes.Buffer
		if err := Write(&b, d, nil); err != nil {
			t.Fatal(err)
		}
		got, err := Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := drawing.TextStyle{Name: "S", FontFile: tt.file, Family: tt.want, Bold: tt.want != ""}
		found := false
		for _, s := range got.TextStyles {
			if s.Name == "S" {
				found = true
				if s != want {
					t.Errorf("%s: read %+v, want %+v", tt.file, s, want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no style S", tt.file)
		}
	}
}
