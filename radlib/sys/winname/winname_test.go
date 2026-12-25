package winname

import (
	"strings"
	"testing"
)

func TestPath(t *testing.T) {
	good := []string{"a", "Pad.exe", "data/read me.txt", " lead", ".hidden", "a/.b/c..d", "Pâd/ñ",
		"console", "com10", "nul-1", "readme.CON", strings.Repeat("x", 255), strings.Repeat("é", 255)}
	bad := []string{"", ".", "..", "/a", "a/", "a//b", "../a", "a/../b", `a\b`, "a:b", "a/b:stream", "C:", "a*", "a?", `a"b`, "a<", "a>", "a|",
		"a.", "a ", "a./b", "a /b", "CON", "nul.txt", "x/Com1", "lpt9.x", "aux ", "com¹", "conin$", "a\x00", "a\tb", "a\u2028", "a\u0085",
		"\xff", strings.Repeat("x", 256), strings.Repeat("😀", 128), strings.Repeat("abcdefg/", 129) + "a"}
	for _, p := range good {
		if err := Path(p); err != nil {
			t.Errorf("Path(%q) = %v", p, err)
		}
	}
	for _, p := range bad {
		if err := Path(p); err == nil {
			t.Errorf("Path(%q) = nil", p)
		}
	}
}

func TestSet(t *testing.T) {
	type add struct {
		p   string
		dir bool
	}
	for _, c := range []struct {
		name string
		adds []add
		ok   bool
	}{
		{"apart", []add{{"a/b", false}, {"a/c", false}, {"b", false}, {"c/b", false}}, true},
		{"folder again", []add{{"a", true}, {"a/b", false}, {"a", true}}, true},
		{"case", []add{{"a.txt", false}, {"A.TXT", false}}, false},
		{"folder case", []add{{"Data/x", false}, {"data/y", false}}, false},
		{"beyond ASCII", []add{{"é", false}, {"É", false}}, false},
		{"twice", []add{{"a", false}, {"a", false}}, false},
		{"file then folder", []add{{"a", false}, {"a/b", false}}, false},
		{"folder then file", []add{{"a/b", false}, {"a", false}}, false},
		{"bad name", []add{{"a:b", false}}, false},
	} {
		var s Set
		var err error
		for _, a := range c.adds {
			if err = s.Add(a.p, a.dir); err != nil {
				break
			}
		}
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
