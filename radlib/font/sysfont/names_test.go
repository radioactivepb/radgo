package sysfont

import (
	"os"
	"path/filepath"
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
