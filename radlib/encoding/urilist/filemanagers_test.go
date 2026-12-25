package urilist

import (
	"os"
	"slices"
	"testing"
)

// What Thunar, Nautilus and Dolphin put on the clipboard reads back as
// the files that were selected (testdata/filemanagers/SOURCE.md).
func TestFileManagers(t *testing.T) {
	if windows {
		t.Skip("the captures hold Unix paths")
	}
	want := []string{
		"%2F literal.txt", "100%.txt", "a b.txt", "back\\slash[1]{2}|^`.txt",
		"quote'\"<>.txt", "semi;colon,and+plus=&.txt", "tab\there.txt",
		"trailing space .txt", "x#1?.txt", "é-日本.txt",
	}
	for i, n := range want {
		want[i] = "/home/u/src/" + n
	}
	slices.Sort(want)
	read := func(name string) []byte {
		b, _ := os.ReadFile("testdata/filemanagers/" + name)
		return b
	}
	for _, fm := range []string{"thunar", "nautilus", "dolphin"} {
		for _, op := range []string{"copy", "cut"} {
			list, gnome, kde := read(fm+"-"+op+".list"), read(fm+"-"+op+".gnome"), read(fm+"-"+op+".kde")
			if list == nil {
				t.Fatalf("%s %s: no capture", fm, op)
			}
			// Each format alone names the files; the cut is told by
			// GNOME's format or KDE's marker.
			for _, in := range [][2][]byte{{list, nil}, {nil, gnome}, {list, gnome}} {
				if in[0] == nil && in[1] == nil {
					continue // Dolphin offers no GNOME format
				}
				f, err := ParseClipboard(in[0], in[1], kde, nil)
				if err != nil {
					t.Fatal(err)
				}
				got := slices.Sorted(slices.Values(f.Paths))
				if !slices.Equal(got, want) {
					t.Errorf("%s %s: %q", fm, op, got)
				}
				if cut := op == "cut" && (in[1] != nil || kde != nil); f.Cut != cut {
					t.Errorf("%s %s: Cut = %v", fm, op, f.Cut)
				}
			}
		}
	}
}

// ASCII white space around a URI and a NUL that ends the data are no part
// of it; KDE's marker is read by its first byte, as KIO reads it.
func TestOtherProgramsEndings(t *testing.T) {
	for _, in := range []string{
		"file:///a\r\n\x00", "file:///a\x00", "\f file:///a \t\f\r\n", "file:///a\n\x00\x00",
	} {
		got, err := Parse([]byte(in), nil)
		if err != nil || !slices.Equal(got, []string{"file:///a"}) {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for in, cut := range map[string]bool{"1": true, "1\x00": true, "0": false, "": false, " 1": false} {
		if f, _ := ParseClipboard(nil, nil, []byte(in), nil); f.Cut != cut {
			t.Errorf("kde %q: Cut = %v", in, f.Cut)
		}
	}
}
