package main

import (
	"image/png"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

type host struct{ fb *gfx.Surface }

func (h *host) Size() (int, int)          { return 900, 640 }
func (h *host) Scale() float64            { return 1 }
func (h *host) Framebuffer() *gfx.Surface { return h.fb }
func (h *host) Present() error            { return nil }
func (h *host) FramePending() bool        { return false }
func (h *host) SetCursor(window.Cursor)   {}

// TestSmokeOffscreen builds the app offscreen, renders every tab in
// light and dark (PNGs in $RADUI_SNAP when set), and checks that every
// control the user can operate has an accessible name.
func TestSmokeOffscreen(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	h := &host{fb: gfx.NewSurface(900, 640)}
	root := widget.NewRoot(h, th)
	s := &smoke{root: root}
	root.SetContent(s.build())
	for i := 0; i < 60; i++ { // more rows than the log shows
		s.logf("test line %d", i)
	}
	interactive := map[a11y.Role]bool{
		a11y.RoleButton: true, a11y.RoleToggleButton: true, a11y.RoleCheckBox: true,
		a11y.RoleTextField: true, a11y.RoleTextArea: true, a11y.RoleComboBox: true,
		a11y.RoleSpinButton: true, a11y.RoleTab: true, a11y.RoleList: true, a11y.RoleMenuItem: true,
	}
	for _, scheme := range []widget.Scheme{widget.Light, widget.Dark} {
		root.SetTheme(th.WithScheme(scheme))
		for i := 0; i < s.tabs.Len(); i++ {
			s.tabs.Select(i)
			if err := root.Frame(); err != nil {
				t.Fatal(err)
			}
			tree := root.AccessTree("smoke")
			for _, n := range tree.Nodes {
				if interactive[n.Role] && strings.TrimSpace(n.Name) == "" {
					t.Errorf("tab %q: a role-%d node at %v has no accessible name", s.tabs.Title(i), n.Role, n.Bounds)
				}
			}
			if dir := os.Getenv("RADUI_SNAP"); dir != "" {
				f, err := os.Create(dir + "/smoke-" + []string{"light", "dark"}[scheme] + "-" + string(rune('1'+i)) + ".png")
				if err != nil {
					t.Fatal(err)
				}
				png.Encode(f, h.fb)
				f.Close()
			}
		}
	}
	// The log follows the last line (#57): its row is in the access tree.
	s.tabs.Select(0)
	if err := root.Frame(); err != nil {
		t.Fatal(err)
	}
	last := s.lines[len(s.lines)-1]
	found := false
	for _, n := range root.AccessTree("smoke").Nodes {
		if strings.Contains(n.Name, last) {
			found = true
		}
	}
	if !found {
		t.Errorf("log does not show the last line %q", last)
	}
	if len(s.lines) == 0 || s.logList.Count() != len(s.lines) {
		t.Errorf("log list has %d rows for %d lines", s.logList.Count(), len(s.lines))
	}
}
