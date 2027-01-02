package main

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
)

func TestRoundTrip(t *testing.T) {
	d := document{code: widget.NewCodeEditor()}
	path := filepath.Join(t.TempDir(), "sample.go")
	for _, s := range []string{"α\r\nβ\r\n", "hello\nworld", "a\r\nb\nc", ""} {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if err := d.load(path); err != nil {
			t.Fatal(err)
		}
		d.code.Replace(0, 0, "// ")
		if err := d.save(path); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "// "+s {
			t.Fatalf("%q %v", got, err)
		}
	}
}

func TestRejectBinary(t *testing.T) {
	d := document{code: widget.NewCodeEditor()}
	d.code.SetText("keep")
	path := filepath.Join(t.TempDir(), "bad")
	for _, s := range []string{"\x00", "\xff"} {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if d.load(path) == nil || d.code.Text() != "keep" {
			t.Fatal("bad input replaced document")
		}
	}
}

func TestFindReplace(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText("a + a")
	bar := widget.NewFindBar(ed, nil)
	bar.OpenReplace()
	bar.SetQuery("a")
	bar.SetReplacement("b")
	if bar.ReplaceAll() != 2 || ed.Text() != "b + b" {
		t.Fatal(ed.Text())
	}
	ed.Undo()
	if ed.Text() != "a + a" {
		t.Fatal(ed.Text())
	}
}
