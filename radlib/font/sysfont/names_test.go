package sysfont

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A font is found by each of its family names (name table IDs 1 and 16,
// every language), with or without the blanks, as fontconfig finds it
// (#164).
func TestOtherNames(t *testing.T) {
	dir := t.TempDir()
	write := func(file string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("zen.ttf", makeNamedFont("WenQuanYi Zen Hei", []nameRecord{
		{1, 0x404, "文泉驛正黑"}, {1, 0x804, "文泉驿正黑"},
	}, 'A', 'Z'))
	write("black.ttf", makeNamedFont("Inter Display Black", []nameRecord{
		{16, 0x409, "Inter Display"},
	}, 'A', 'Z'))
	write("dejavu.ttf", makeFont("DejaVu Sans", 'A', 'Z'))
	// Another name of one font is the family of another.
	write("nova.ttf", makeNamedFont("Gill Nova", []nameRecord{{1, 0x409, "Gill"}, {16, 0x409, "Gill Nova"}}, 'A', 'Z'))
	write("gill.ttf", makeFont("Gill", 'A', 'B'))
	fonts := Scan(dir)
	idx := NewIndex(fonts, nil)

	for name, want := range map[string]string{
		"文泉驛正黑":               "zen.ttf",
		"文泉驿正黑":               "zen.ttf",
		"wenquanyi zen hei":   "zen.ttf",
		"Inter Display Black": "black.ttf",
		"Inter Display":       "black.ttf",
		"DejaVuSans":          "dejavu.ttf",
		"Gill":                "gill.ttf", // a family before another name
		"Gill Nova":           "nova.ttf",
	} {
		f, ok := Match(fonts, []string{"Missing", name}, 400, false)
		if !ok || filepath.Base(f.Path) != want {
			t.Errorf("Match(%q) = %q, %v; want %s", name, filepath.Base(f.Path), ok, want)
		}
		f, ok = idx.Match('A', []string{name}, 400, false)
		if !ok || filepath.Base(f.Path) != want {
			t.Errorf("Index.Match(%q) = %q; want %s", name, filepath.Base(f.Path), want)
		}
		if !idx.lacks(name, "a") {
			t.Errorf("lacks(%q) does not look into the font", name)
		}
	}
}

// A name of only spaces folds to nothing: it names no font, and a
// request for it, or for "", matches none (#164).
func TestBlankNames(t *testing.T) {
	dir := t.TempDir()
	for file, data := range map[string][]byte{
		"a.ttf": makeNamedFont("Alpha", []nameRecord{{1, 0x404, "  "}, {1, 0x804, " "}}, 'A', 'Z'),
		"b.ttf": makeFont("   ", 'A', 'Z'),
	} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fonts := Scan(dir)
	// The named font first: Index.Match's last resort takes the first.
	slices.SortFunc(fonts, func(a, b Font) int { return cmp.Compare(a.Path, b.Path) })
	if len(fonts) != 2 || fonts[0].others != "" {
		t.Fatalf("fonts %+v, want two, the first without other names", fonts)
	}
	idx := NewIndex(fonts, nil)
	for _, name := range []string{"", " ", "   "} {
		if f, ok := Match(fonts, []string{name}, 400, false); ok {
			t.Errorf("Match(%q) = %q, want none", name, filepath.Base(f.Path))
		}
		// Index.Match goes on to any font with the rune, the first one.
		if f, ok := idx.Match('A', []string{name}, 400, false); !ok || filepath.Base(f.Path) != "a.ttf" {
			t.Errorf("Index.Match(%q) = %q; want a.ttf", name, filepath.Base(f.Path))
		}
		if idx.lacks(name, "0") {
			t.Errorf("lacks(%q) looks into a font", name)
		}
	}
}
