package render

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// A bold or italic style that names the file of the regular face gets its
// own face where there is one.
func TestFaceOfRegularFile(t *testing.T) {
	list := sysfont.Scan(filepath.FromSlash("../../font/outlinetext/fonts"))
	const regular, bold = "LiberationSans-Regular.ttf", "LiberationSans-Bold.ttf"
	// The directory has no italic face: a copy of the bold one's entry
	// stands for it.
	const italic = "italic"
	i := slices.IndexFunc(list, func(f sysfont.Font) bool { return filepath.Base(f.Path) == bold })
	b, err := os.ReadFile(list[i].Path)
	if err != nil {
		t.Fatal(err)
	}
	slanted := list[i]
	slanted.Path = filepath.Join(t.TempDir(), italic)
	slanted.Style.Weight, slanted.Style.Italic = 400, true
	if err := os.WriteFile(slanted.Path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	list = append(list, slanted)
	for _, c := range []struct {
		ts   drawing.TextStyle
		want string
	}{
		{drawing.TextStyle{FontFile: regular, Family: "Liberation Sans"}, regular},
		{drawing.TextStyle{FontFile: regular, Family: "Liberation Sans", Bold: true}, bold},
		{drawing.TextStyle{FontFile: regular, Family: "Liberation Sans", Italic: true}, italic},
		{drawing.TextStyle{FontFile: bold, Family: "Liberation Sans"}, bold},
		{drawing.TextStyle{FontFile: regular, Family: "Missing", Italic: true}, regular}, // for want of a better one
	} {
		f := &Fonts{system: true, list: list, open: map[string]*face{}}
		x := f.find(&c.ts)
		got := ""
		for k, o := range f.open {
			if o == x {
				path, _, _ := strings.Cut(k, "\x00")
				got = filepath.Base(path)
			}
		}
		if got != c.want {
			t.Errorf("%+v: %q, want %q", c.ts, got, c.want)
		}
	}
}
