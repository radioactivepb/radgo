package text

import (
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// loaded returns the families of fonts, in order.
func loaded(t *testing.T, fonts []*Font, err error) []string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range fonts {
		out = append(out, f.Family())
	}
	return out
}

// A proportional monospace default, as Fedora's Vazirmatn in an Arabic
// locale, is passed over for a fixed-width font and kept as the first
// fallback; the font chosen in the desktop's settings is not (#155).
// Here DejaVu Sans stands for the proportional font.
func TestMonospaceFixedWidth(t *testing.T) {
	const second = "notosansmono-vf-w700-wd80.ttf"
	c := testCatalog(t, "dejavu.ttf", "notosansmono-vf-subset.ttf", second, "inter.otf")
	// The second fixed-width file is another family to the catalog.
	i := slices.IndexFunc(c.all, func(f sysfont.Font) bool { return filepath.Base(f.Path) == second })
	c.all[i].Family = "Other Mono"
	otherPath := c.all[i].Path
	// Another proportional font, for one the user chose.
	prop := slices.IndexFunc(c.all, func(f sysfont.Font) bool { return filepath.Base(f.Path) == "inter.otf" })
	c.all[prop].Family = "Chosen Prop"

	for _, tc := range []struct {
		name   string
		fams   []string
		chosen string
		want   []string // the first fonts
	}{
		{"proportional default", []string{"Missing", "DejaVu Sans", "Noto Sans Mono"}, "",
			[]string{"Noto Sans Mono", "DejaVu Sans"}},
		{"chosen proportional", []string{"DejaVu Sans", "Noto Sans Mono"}, "dejavu sans",
			[]string{"DejaVu Sans"}},
		{"chosen not installed", []string{"DejaVu Sans", "Noto Sans Mono"}, "Missing",
			[]string{"Noto Sans Mono", "DejaVu Sans"}},
		// The chosen font lacks the locale's letters, so it is listed
		// after the default.
		{"chosen further down", []string{"DejaVu Sans", "Noto Sans Mono", "Other Mono"}, "Other Mono",
			[]string{"Noto Sans Mono", "DejaVu Sans"}}, // Font.Family is the file's
		{"chosen proportional further down", []string{"DejaVu Sans", "Noto Sans Mono", "Chosen Prop"}, "Chosen Prop",
			[]string{"Inter", "DejaVu Sans"}},
		{"fixed default", []string{"Noto Sans Mono", "DejaVu Sans"}, "",
			[]string{"Noto Sans Mono", "DejaVu Sans"}},
		{"no fixed-width font", []string{"DejaVu Sans"}, "",
			[]string{"DejaVu Sans"}},
	} {
		fonts, err := c.monospace(tc.fams, tc.chosen, 400)
		got := loaded(t, fonts, err)
		if len(got) < len(tc.want) || !slices.Equal(got[:len(tc.want)], tc.want) {
			t.Errorf("%s: fonts %q, want %q first", tc.name, got, tc.want)
		}
		if tc.name == "chosen further down" && fonts[0] != c.opened[otherPath+"#0"] {
			t.Errorf("%s: not the chosen font", tc.name)
		}
	}

	// No chosen font is "", not one whose family name is empty.
	c.all[prop].Family = ""
	fonts, err := c.monospace([]string{"DejaVu Sans", "Noto Sans Mono"}, "", 400)
	if got := loaded(t, fonts, err); len(got) == 0 || got[0] != "Noto Sans Mono" {
		t.Errorf("no chosen font: fonts %q, want Noto Sans Mono first", got)
	}
}
