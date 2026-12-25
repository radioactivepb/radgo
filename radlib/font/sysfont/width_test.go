package sysfont

import (
	"os"
	"path/filepath"
	"testing"
)

// widthFace returns a font of the typographic family Fam and the style named
// style, whose legacy family is family, with the OS/2 width class width.
func widthFace(family, style string, weight uint16, italic bool, width uint16) []byte {
	font := makeNamedFont(family, []nameRecord{{16, 0x409, "Fam"}, {17, 0x409, style}}, ascii...)
	os2 := make([]byte, 96)
	be.PutUint16(os2, 4)
	be.PutUint16(os2[4:], weight)
	be.PutUint16(os2[6:], width)
	if italic {
		be.PutUint16(os2[62:], 1)
	}
	return withTables(font, map[string][]byte{"OS/2": os2})
}

// The faces of another width are of the family too, as Arial Narrow is of
// Arial. They are not chosen for it, whichever file comes first (#534).
func TestMatchWidth(t *testing.T) {
	faces := []struct {
		name   string
		weight uint16
		italic bool
	}{{"Regular", 400, false}, {"Bold", 700, false}, {"Italic", 400, true}, {"Bold Italic", 700, true}}
	for _, other := range []struct {
		name  string
		word  string
		width uint16
	}{
		{"by the table", "", 3},
		{"by the table, wide", "", 7},
		{"by the name", "Narrow ", 5},
		{"by both", "Condensed ", 3},
	} {
		dir := t.TempDir()
		for _, f := range faces {
			for file, data := range map[string][]byte{
				"m " + f.name: widthFace("Fam", f.name, f.weight, f.italic, 5),
				"a " + f.name: widthFace("Fam Other", other.word+f.name, f.weight, f.italic, other.width),
				"z " + f.name: widthFace("Fam Other", other.word+f.name, f.weight, f.italic, other.width),
			} {
				if err := os.WriteFile(filepath.Join(dir, file+".ttf"), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		fonts := Scan(dir)
		if len(fonts) != 12 {
			t.Fatalf("%d fonts, want 12", len(fonts))
		}
		idx := NewIndex(fonts, nil)
		for _, f := range faces {
			for family, want := range map[string]string{"Fam": "m ", "Fam Other": "a "} {
				got, _ := Match(fonts, []string{family}, int(f.weight), f.italic)
				if b := filepath.Base(got.Path); b != want+f.name+".ttf" {
					t.Errorf("%s: Match(%s, %d, %v) = %s, want %s", other.name, family, f.weight, f.italic, b, want+f.name)
				}
				if x, _ := idx.Match('A', []string{family}, int(f.weight), f.italic); x != got {
					t.Errorf("%s: Index.Match(%s) = %s, want %s", other.name, family, x.Path, got.Path)
				}
			}
		}
	}
}
