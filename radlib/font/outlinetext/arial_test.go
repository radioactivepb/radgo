package outlinetext

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// The bold template font is read as its file has it, so a variable font
// that could be drawn bold does not take the place of a static face that
// is bold (#292).
func TestArialStaticBold(t *testing.T) {
	dir := t.TempDir()
	font := func(name string, weight int) sysfont.Font {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		return sysfont.Font{Path: p, Info: sfnt.Info{Family: "Arial", Style: sfnt.Style{Weight: weight}}}
	}
	variable := font("variable", 400)
	variable.Variable, variable.MinWeight, variable.MaxWeight = true, 100, 900
	regular, bold := arialOf([]sysfont.Font{variable, font("semibold", 600)})
	if string(regular) != "variable" || string(bold) != "semibold" {
		t.Errorf("regular %q, bold %q; want variable and semibold", regular, bold)
	}
}
