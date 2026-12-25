package sysfont

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// fontCopy writes a copy of one of sfnt's test fonts to path.
func fontCopy(t *testing.T, name, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "sfnt", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Scan() reads the files the system lists, once each, and leaves out what
// isn't a font file it can read by a full path. Scan(dirs...) doesn't look
// at the list.
func TestScanRegistered(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkg := fontCopy(t, "inter-subset.otf", filepath.Join(tmp, "package", "shared.otf"))
	dir := filepath.Join(tmp, "dir")
	inDir := fontCopy(t, "dejavu-subset.ttf", filepath.Join(dir, "in.ttf"))
	again := fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "a-package", "in.ttf"))
	far := fontCopy(t, "inter-subset.otf", filepath.Join(tmp, "far", "far.ttf"))
	text := filepath.Join(tmp, "package", "font.fon")
	fontCopy(t, "inter-subset.otf", text)

	old := registeredFiles
	t.Cleanup(func() { registeredFiles = old })
	registeredFiles = func() []string {
		return []string{
			pkg, pkg, inDir, again,
			filepath.Join(tmp, "gone", "old.ttf"), // left by an update
			"arial.ttf", "", text, tmp,
			// A network path, written with forward slashes.
			`\\server\share\far.ttf`, "/" + filepath.ToSlash(far),
			// The same on Windows, where the form above isn't a full
			// path: a double slash that names a file without a network.
			"//?/" + filepath.ToSlash(far),
		}
	}

	paths := func(fonts []Font) (under []string) {
		for _, f := range fonts {
			if rel, err := filepath.Rel(tmp, f.Path); err == nil && filepath.IsLocal(rel) {
				under = append(under, filepath.ToSlash(rel))
			} else if f.registered {
				under = append(under, f.Path)
			}
		}
		slices.Sort(under)
		return under
	}
	all := Scan()
	want := []string{"a-package/in.ttf", "dir/in.ttf", "package/shared.otf"}
	if got := paths(all); !slices.Equal(got, want) {
		t.Errorf("Scan() found %q, want %q", got, want)
	}
	if got := paths(Scan(dir)); !slices.Equal(got, []string{"dir/in.ttf"}) {
		t.Errorf("Scan(dir) found %q", got)
	}
}

// A face both in a font directory and only in the system's list: the
// directory's comes first, whatever their paths.
func TestRegisteredComesAfter(t *testing.T) {
	tmp := t.TempDir()
	for _, env := range []string{"HOME", "XDG_DATA_HOME", "LOCALAPPDATA", "WINDIR"} {
		t.Setenv(env, filepath.Join(tmp, env))
	}
	t.Setenv("XDG_DATA_DIRS", filepath.Join(tmp, "data"))
	// Listed under names that sort before the directory's.
	first := fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "XDG_DATA_HOME", "fonts", "z.ttf"))
	fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "WINDIR", "Fonts", "z.ttf"))
	fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "HOME", "Library", "Fonts", "z.ttf"))
	listed := fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "A", "a.ttf"))
	old := registeredFiles
	t.Cleanup(func() { registeredFiles = old })
	registeredFiles = func() []string { return []string{listed} }

	family := Scan(filepath.Dir(first))[0].Family
	got, ok := Match(Scan(), []string{family}, 400, false)
	if !ok || got.registered {
		t.Errorf("Match(%q) = %s, %v; want the file in a font directory", family, got.Path, ok)
	}
}

// A fallback comes from a font directory where one has the text, also when
// a font that only the system's list names sorts before it.
func TestFallbackPrefersFolders(t *testing.T) {
	tmp := t.TempDir()
	listed := Font{Path: fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "a.ttf")), registered: true}
	listed.Family, listed.Style.Weight = "A", 400
	own := Font{Path: fontCopy(t, "dejavu-subset.ttf", filepath.Join(tmp, "b.ttf"))}
	own.Family, own.Style.Weight = "B", 400
	x := NewIndex([]Font{listed, own}, nil)
	if f, ok := x.Match('A', nil, 400, false); !ok || f.Family != "B" {
		t.Errorf("fallback = %q, %v, want B", f.Family, ok)
	}
	if f, ok := x.Match('A', []string{"A"}, 400, false); !ok || f.Family != "A" {
		t.Errorf("by name = %q, %v, want A", f.Family, ok)
	}
	x = NewIndex([]Font{listed}, nil)
	if f, ok := x.Match('A', nil, 400, false); !ok || f.Family != "A" {
		t.Errorf("only listed = %q, %v, want A", f.Family, ok)
	}
}
