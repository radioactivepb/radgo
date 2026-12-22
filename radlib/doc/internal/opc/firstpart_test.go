package opc

import (
	"fmt"
	"strings"
	"testing"
)

func TestFirstPart(t *testing.T) {
	rel := func(target string, external bool) Rel {
		return Rel{Type: "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles", Target: target, External: external}
	}
	rels := []Rel{rel("http://x", true), rel("/word/bad.xml", false), rel("/word/Bad.xml", false), rel("/word/bad.xml", false),
		{Type: "http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering", Target: "/word/n.xml"},
		rel("/word/good.xml", false), rel("/word/good.xml", false), rel("/word/more.xml", false)}
	var got []string
	FirstPart(rels, "/styles", func(part string) bool {
		got = append(got, part)
		return part == "/word/good.xml"
	})
	if want := "/word/bad.xml /word/good.xml"; strings.Join(got, " ") != want {
		t.Errorf("read %q, want %s", got, want)
	}
	rels = nil
	for i := range 100 {
		rels = append(rels, rel(fmt.Sprintf("/word/bad%d.xml", i), false))
	}
	n := 0
	FirstPart(rels, "/styles", func(string) bool { n++; return false })
	if n != maxPartTries {
		t.Errorf("%d broken parts read, want %d", n, maxPartTries)
	}
}
