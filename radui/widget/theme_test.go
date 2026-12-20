package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

func TestThemeOverride(t *testing.T) {
	red := gfx.RGB(200, 30, 40)
	btn := NewPrimaryButton("Delete", nil)
	plain := NewPrimaryButton("Keep", nil)
	big := NewLabel("Big")
	small := NewLabel("Big")
	col := Column(btn, plain, big, small).WithAlign(AlignStart)
	calls := 0
	btn.SetThemeFunc(func(in *Theme) *Theme { calls++; return in.WithAccent(red) })
	r, host := newTestRoot(t, 300, 200, col)

	if got := btn.Theme().Accent; got != red {
		t.Fatalf("override accent = %v", got)
	}
	if plain.Theme() != r.Theme() {
		t.Fatal("sibling does not see the root theme")
	}
	// Derived once per inherited theme, not per call.
	btn.Theme()
	btn.Theme()
	if calls != 1 {
		t.Errorf("theme func ran %d times", calls)
	}
	// The override paints.
	fb := host.Framebuffer()
	r.Paint(fb)
	br := btn.WindowRect()
	if px := fb.Pixel(int(br.X+4), int(br.Y+br.H/2)); px != red {
		t.Errorf("button face = %v, want %v", px, red)
	}
	pr := plain.WindowRect()
	if px := fb.Pixel(int(pr.X+4), int(pr.Y+pr.H/2)); px != r.Theme().Accent {
		t.Errorf("plain face = %v, want the root accent", px)
	}

	// Follows the root's scheme switch.
	r.SetTheme(r.Theme().WithScheme(Dark))
	r.Layout()
	if th := btn.Theme(); th.Scheme != Dark || th.Accent != red {
		t.Errorf("after dark switch: scheme %v accent %v", th.Scheme, th.Accent)
	}

	// A fixed theme with a bigger font makes the label taller.
	h0 := small.Rect().H
	bt := *r.Theme()
	bt.FontSize = 28
	big.SetTheme(&bt)
	r.Layout()
	if big.Rect().H < 1.5*h0 {
		t.Errorf("label with 28px theme is %v tall, 14px one %v", big.Rect().H, h0)
	}
	big.SetTheme(nil)
	r.Layout()
	if big.Rect().H != h0 {
		t.Errorf("after removing the override: %v, want %v", big.Rect().H, h0)
	}
}

func TestLayerInheritsOwnerTheme(t *testing.T) {
	d := NewDropdown([]string{"a", "b"}, 0, nil)
	d.SetThemeFunc(func(in *Theme) *Theme { return in.WithAccent(gfx.RGB(10, 150, 60)) })
	r, _ := newTestRoot(t, 300, 200, Column(d).WithAlign(AlignStart))
	d.open()
	r.Layout()
	ls := r.Layers()
	if len(ls) != 1 {
		t.Fatalf("%d layers", len(ls))
	}
	if got := ls[0].Widget.WidgetBase().Theme(); got != d.Theme() {
		t.Error("menu does not take its dropdown's theme")
	}
}
