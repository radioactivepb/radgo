package fontfile

import "testing"

func TestFace(t *testing.T) {
	for _, c := range []struct {
		file, family string
		bold, italic bool
		want         string
	}{
		{"arial.ttf", "Arial", true, false, "arialbd.ttf"}, // as AutoCAD 2004 saved it
		{"times.ttf", "Times New Roman", false, true, "timesi.ttf"},
		{"TIMES.TTF", "", true, true, "timesbi.ttf"},
		{"ARIAL.TTF", "", false, false, "ARIAL.TTF"},
		{"arialbd.ttf", "Arial", true, false, "arialbd.ttf"},
		{"arial.ttf", "Other", true, false, "arial.ttf"},
		{"other.ttf", "Other", true, true, "other.ttf"},
		{`C:\Fonts\arial.ttf`, "Arial", true, false, `C:\Fonts\arial.ttf`},
		{"txt.shx", "", true, true, "txt.shx"},
		{"", "", true, true, ""},
	} {
		if got := Face(c.file, c.family, c.bold, c.italic); got != c.want {
			t.Errorf("Face(%q, %q, %v, %v) = %q, want %q", c.file, c.family, c.bold, c.italic, got, c.want)
		}
	}
}
