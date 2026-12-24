package main

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget/dock"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// A panel moved to the other window is in that window at the next start.
func TestMovedPanelIsSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "windows.toml")
	a := build(path)
	if !a.tools.Move("files", "", dock.End) {
		t.Fatal("Move")
	}
	a.tools.OnChange() // as after a move the user made

	b := build(path)
	has := func(d *dock.Dock) bool {
		var find func(dock.Node) bool
		find = func(n dock.Node) bool {
			for _, id := range n.Panels {
				if id == "files" {
					return true
				}
			}
			for _, c := range n.Children {
				if find(c) {
					return true
				}
			}
			return false
		}
		return find(d.Layout().Root)
	}
	if has(b.project) || !has(b.tools) {
		t.Errorf("files: in Project %t, in Tools %t", has(b.project), has(b.tools))
	}
}
