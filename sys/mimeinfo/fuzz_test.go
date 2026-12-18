package mimeinfo

import (
	"testing"
)

func FuzzParseMagic(f *testing.F) {
	f.Add(mimeinfoMagic(
		mimeinfoSection{50, "image/png", []mimeinfoRule{{value: "\x89PNG"}, {indent: 1, start: 4, value: "\r\n", mask: "\xff\x0f", rng: 3}}},
		mimeinfoSection{40, "a/b", []mimeinfoRule{{value: "\x01\x02\x03\x04", word: 4}}},
	), []byte("\x89PNG\r\n"))
	f.Add([]byte(magicHeader+"[50:a/b]\n>0=\x00\x0b__NOMAGIC__\n"), []byte("x"))
	f.Fuzz(func(t *testing.T, file, data []byte) {
		secs, _, size, _ := parseMagic(file)
		if size < 0 || len(secs) > maxSections {
			t.Fatalf("size %d, %d sections", size, len(secs))
		}
		db := &DB{magic: secs}
		db.TypeOf("", data)
	})
}

func FuzzParseGlobs(f *testing.F) {
	f.Add([]byte("50:text/x-go:*.go\n50:a/b:[!x]*.C:cs\n10:a/c:readme*\n"), "README.Go")
	f.Fuzz(func(t *testing.T, file []byte, name string) {
		db := &DB{}
		for _, v2 := range []bool{true, false} {
			gs, _, _ := parseGlobs(file, v2)
			for _, g := range gs {
				db.addGlob(g)
			}
		}
		db.TypeOf(name, nil)
	})
}

func FuzzParseComments(f *testing.F) {
	f.Add([]byte(mimeinfoGoXML), "pt-BR")
	f.Add([]byte(`<mime-type><comment xml:lang="x">a<b/>c</comment></mime-type>`), "x")
	f.Fuzz(func(t *testing.T, b []byte, lang string) {
		set, _ := parseComments(b)
		if len(set) > maxCommentLang {
			t.Fatal(len(set))
		}
		for _, s := range set {
			if len(s) > maxCommentLen {
				t.Fatal(len(s))
			}
		}
		langCandidates(lang)
	})
}

func FuzzPairs(f *testing.F) {
	f.Add([]byte("a/b c/d\n#x\nbad\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, sep := range []byte{' ', ':'} {
			ps, _ := parsePairs(b, sep)
			for _, p := range ps {
				if p[0] == "" || p[1] == "" {
					t.Fatal(p)
				}
			}
		}
	})
}
