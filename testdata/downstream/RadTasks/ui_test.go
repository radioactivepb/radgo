package main

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"path/filepath"
	"testing"
)

func TestWindow(t *testing.T) {
	s, err := open(filepath.Join(t.TempDir(), "ui.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 720, Height: 560})
	h.Root().SetContent(s.build(h.Root()))
	h.Frame()
	h.Type("Check saved tasks")
	h.Find(a11y.RoleButton, "Add").Click()
	rows, err := s.list("Open", "Check saved tasks")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}
