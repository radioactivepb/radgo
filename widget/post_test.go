package widget

import (
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

func TestRootPost(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	var mu sync.Mutex
	got := 0
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.Post(func() { mu.Lock(); got++; mu.Unlock() }) }()
	}
	wg.Wait()
	if got != 0 {
		t.Fatal("posted work ran before Frame")
	}
	r.Frame()
	if got != 10 {
		t.Fatalf("ran %d of 10", got)
	}
}

func TestTreeSelectNodeAndIcon(t *testing.T) {
	kids := map[string][]string{"a": {"a/1", "a/2"}}
	tr := NewTree([]string{"a", "b"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.HasChildren = func(n string) bool { return len(kids[n]) > 0 }
	drawn := map[string]bool{}
	tr.Icon = func(n string) Icon {
		return func(p *Painter, r gfx.Rect, c gfx.Color) { drawn[n] = true }
	}
	r, _ := newTestRoot(t, 200, 200, tr)
	if tr.SelectNode("a/1") {
		t.Fatal("selected a hidden node")
	}
	tr.SetExpanded("a", true)
	if !tr.SelectNode("a/2") || tr.SelectedNodes()[0] != "a/2" {
		t.Fatalf("SelectNode: %v", tr.SelectedNodes())
	}
	r.Frame()
	r.Paint(r.host.(*testHost).Framebuffer())
	if !drawn["a"] || !drawn["a/2"] {
		t.Errorf("icons drawn: %v", drawn)
	}
}
