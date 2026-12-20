package widget

import (
	"encoding/json"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/toml"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestTokensDefault(t *testing.T) {
	for _, s := range []Scheme{Light, Dark} {
		th := testTheme(t, s)
		want := LightPalette
		if s == Dark {
			want = DarkPalette
		}
		if th.Palette != want || (Tokens{}).Palette(s) != want {
			t.Errorf("scheme %v: zero tokens changed the built-in palette", s)
		}
		if th.FontSize != 14 || th.Radius != 5 || th.ControlHeight != 30 || th.Spacing != 8 ||
			th.Padding != 10 || th.BorderWidth != 1 || th.FocusWidth != 2 || th.Type != defaultTypeScale {
			t.Errorf("scheme %v: default metrics changed: %+v", s, th)
		}
		if got := th.TypeSize(TypeCaption); got != 12 {
			t.Errorf("caption size %v, want 12", got)
		}
		if got := th.WithTokens(Tokens{}); got.Palette != th.Palette || got.ControlHeight != 30 {
			t.Error("WithTokens(zero) changed the theme")
		}
	}
}

func contrast(a, b gfx.Color) float64 {
	return colorspace.Contrast(colorspace.FromColor(a), colorspace.FromColor(b))
}

func TestTokensColors(t *testing.T) {
	base := testTheme(t, Light)
	teal := gfx.RGB(0, 150, 136)
	th := base.WithTokens(Tokens{Accent: teal, Neutral: gfx.RGB(150, 110, 70)})
	if th.Accent != teal || th.Tokens().Accent != teal {
		t.Errorf("accent %v", th.Accent)
	}
	// The neutral tint changes the hue of the greys, not their lightness.
	w0, w1 := colorspace.FromColor(base.Window).OKLCH(), colorspace.FromColor(th.Window).OKLCH()
	if d := w1.L - w0.L; d > 0.01 || d < -0.01 {
		t.Errorf("tint moved the window lightness %v to %v", w0.L, w1.L)
	}
	if th.Window == base.Window || th.Border == base.Border {
		t.Error("neutral tint left the greys alone")
	}
	if c := colorspace.FromColor(th.Text).OKLCH(); c.C > 0.03 {
		t.Errorf("text too colourful: chroma %v", c.C)
	}
	// Switching scheme keeps the tokens.
	dark := th.WithScheme(Dark)
	if dark.Accent != teal || dark.Window == DarkPalette.Window || dark.Tokens() != th.Tokens() {
		t.Error("WithScheme lost the tokens")
	}
	if dark.WithScheme(Light).Palette != th.Palette {
		t.Error("light, dark, light is not the same palette")
	}

	// Status colours stay readable on both schemes, whatever the seed.
	for _, seed := range []gfx.Color{gfx.RGB(255, 230, 0), gfx.RGB(0, 0, 90), gfx.RGB(120, 255, 120), gfx.RGB(255, 40, 40)} {
		tk := Tokens{Danger: seed, Warning: seed, Success: seed}
		for _, s := range []Scheme{Light, Dark} {
			p := tk.Palette(s)
			for _, c := range []gfx.Color{p.Danger, p.Warning, p.Success} {
				if r := contrast(c, p.Window); r < 3 {
					t.Errorf("seed %v scheme %v: status colour %v has contrast %.2f on the window", seed, s, c, r)
				}
			}
		}
	}

	// Contrast raises the text and border contrast in both schemes.
	for _, s := range []Scheme{Light, Dark} {
		p0, p1 := Tokens{}.Palette(s), Tokens{Contrast: 1}.Palette(s)
		if contrast(p1.TextMuted, p1.Window) <= contrast(p0.TextMuted, p0.Window) ||
			contrast(p1.Border, p1.Window) <= contrast(p0.Border, p0.Window) {
			t.Errorf("scheme %v: Contrast did not raise contrast", s)
		}
	}
}

func TestTokensSizes(t *testing.T) {
	base := testTheme(t, Light)
	th := base.WithTokens(Tokens{FontSize: 16, Unit: 5, Radius: 8, Density: -1})
	if th.FontSize != 16 || th.Spacing != 10 || th.Radius != 8 {
		t.Errorf("sizes %v %v %v", th.FontSize, th.Spacing, th.Radius)
	}
	if th.ControlHeight >= 16*30/14.0 || th.Padding >= 12.5 {
		t.Errorf("compact density did not shrink controls: %v %v", th.ControlHeight, th.Padding)
	}
	if sq := base.WithTokens(Tokens{Square: true, Radius: 8}); sq.Radius != 0 {
		t.Errorf("Square kept radius %v", sq.Radius)
	}
	if roomy := base.WithTokens(Tokens{Density: 1}); roomy.ControlHeight <= 30 {
		t.Errorf("comfortable density height %v", roomy.ControlHeight)
	}
	r := base.WithTokens(Tokens{TypeRatio: 1.25})
	for i := TypeH1; i < TypeH6; i++ {
		if r.Type[i].Scale <= r.Type[i+1].Scale {
			t.Errorf("heading %d not larger than the next", i-TypeH1+1)
		}
	}
	if r.Type[TypeH5].Scale != 1 || r.Type[TypeH1].Scale < 2.4 {
		t.Errorf("ratio headings %v", r.Type)
	}
}

func TestAccentFollowsSystem(t *testing.T) {
	host := newTestHost(200, 100)
	brand := gfx.RGB(0, 150, 136)
	r := NewRoot(host, testTheme(t, Light).WithTokens(Tokens{Accent: brand, Radius: 9}))
	r.SetContent(NewLabel("x"))
	r.Frame()
	sys := gfx.RGB(200, 40, 120)
	r.Handle(window.AppearanceEvent{Accent: sys, HasAccent: true})
	if r.Theme().Accent != sys || r.Theme().Radius != 9 {
		t.Errorf("system accent: %v radius %v", r.Theme().Accent, r.Theme().Radius)
	}
	r.Handle(window.AppearanceEvent{})
	if r.Theme().Accent != brand {
		t.Errorf("app accent not restored: %v", r.Theme().Accent)
	}
}

func TestTypeRoles(t *testing.T) {
	h := NewHeading("Title")
	body := NewLabel("body")
	r, _ := newTestRoot(t, 300, 200, Column(h, body))
	if f := h.face(); f.Size != r.Theme().TypeSize(TypeTitle) || h.Theme().Type[TypeTitle].Style != Bold {
		t.Errorf("heading size %v", f.Size)
	}
	// Restyling the type scale restyles labels by role.
	big := *r.Theme()
	big.Type[TypeTitle] = TypeSpec{Scale: 2, Style: Italic}
	r.SetTheme(&big)
	r.Layout()
	if f := h.face(); f.Size != 28 {
		t.Errorf("heading after restyle %v", f.Size)
	}
	if f := body.face(); f.Size != 14 {
		t.Errorf("body changed: %v", f.Size)
	}
	// Explicit fields still win.
	h.FontSize = 10
	if f := h.face(); f.Size != 10 {
		t.Errorf("FontSize override %v", f.Size)
	}

	// Markdown headings follow the theme's H sizes.
	v := NewMarkdownView("# Big\n\ntext\n")
	r.SetContent(v)
	r.Layout()
	hd := v.WidgetFor(&v.Blocks()[0])
	h1 := func() float64 { return hd.WidgetBase().Rect().H }
	before := h1()
	th := *r.Theme()
	th.Type[TypeH1].Scale = 3
	r.SetTheme(&th)
	r.Layout()
	hd = v.WidgetFor(&v.Blocks()[0])
	if h1() <= before {
		t.Errorf("H1 did not grow with the type scale: %v -> %v", before, h1())
	}
}

func TestKeepAccent(t *testing.T) {
	brand := gfx.RGB(0, 150, 136)
	desk := gfx.RGB(200, 40, 120)
	r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
	r.SetTheme(r.Theme().WithTokens(Tokens{Accent: brand}))
	want := r.Theme().Accent

	r.KeepAccent = true
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark, Accent: desk, HasAccent: true})
	if r.Theme().Scheme != Dark || r.Theme().Tokens().Accent != brand {
		t.Fatalf("KeepAccent: scheme %v, accent token %v", r.Theme().Scheme, r.Theme().Tokens().Accent)
	}

	// Without KeepAccent the desktop's accent wins while it is reported.
	r.KeepAccent = false
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight, Accent: desk, HasAccent: true})
	if r.Theme().Accent != desk {
		t.Fatalf("desktop accent not taken: %v", r.Theme().Accent)
	}
	// The app sets a theme of its own meanwhile: when the desktop stops
	// reporting an accent, that theme's accent stays (not the old one).
	other := gfx.RGB(240, 140, 0)
	r.SetTheme(r.Theme().WithTokens(Tokens{Accent: other}))
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
	if r.Theme().Tokens().Accent != other {
		t.Fatalf("app theme lost: accent token %v", r.Theme().Tokens().Accent)
	}
	r.SetTheme(r.Theme().WithTokens(Tokens{Accent: brand}))
	if r.Theme().Accent != want {
		t.Fatalf("accent %v, want %v", r.Theme().Accent, want)
	}
}

func TestTokensText(t *testing.T) {
	in := Tokens{Accent: gfx.RGB(0, 150, 136), FontSize: 15, Square: true}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"accent":"#009688","font_size":15,"square":true}`; string(b) != want {
		t.Fatalf("json %s, want %s", b, want)
	}
	var out Tokens
	if err := json.Unmarshal(b, &out); err != nil || out != in {
		t.Fatalf("json round trip %+v, %v", out, err)
	}
	tb, err := toml.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var tout Tokens
	if err := toml.Unmarshal(tb, &tout); err != nil || tout != in {
		t.Fatalf("toml round trip %+v, %v\n%s", tout, err, tb)
	}
	if err := toml.Unmarshal([]byte("accent = \"#f80\"\nradius = 8\n"), &tout); err != nil || tout.Accent != gfx.RGB(255, 136, 0) || tout.Radius != 8 {
		t.Fatalf("toml file: %+v, %v", tout, err)
	}
}

func TestTokensClamped(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	got := Tokens{
		FontSize: -3, Unit: inf, Radius: 1e9, Contrast: 7, Density: -9, TypeRatio: 50,
	}.Clamped()
	want := Tokens{Radius: 64, Contrast: 1, Density: -1, TypeRatio: 3}
	if got != want {
		t.Errorf("Clamped = %+v, want %+v", got, want)
	}
	got = Tokens{FontSize: nan, Unit: nan, Radius: nan, Contrast: nan, Density: nan, TypeRatio: nan}.Clamped()
	if got != (Tokens{}) {
		t.Errorf("NaN tokens became %+v", got)
	}
	if got := (Tokens{FontSize: 1}).Clamped().FontSize; got != 6 {
		t.Errorf("small font size %v", got)
	}
	if got := (Tokens{FontSize: 1000, Unit: 99}).Clamped(); got.FontSize != 96 || got.Unit != 32 {
		t.Errorf("large sizes %+v", got)
	}
	if got := (Tokens{TypeRatio: 0.5}).Clamped().TypeRatio; got != 0 {
		t.Errorf("ratio below 1 kept: %v", got)
	}
	in := Tokens{FontSize: 16, Unit: 5, Radius: 8, Contrast: 0.5, Density: 0.5, TypeRatio: 1.25}
	if in.Clamped() != in {
		t.Errorf("valid tokens changed: %+v", in.Clamped())
	}
}

func TestWithTokensClampsSizes(t *testing.T) {
	base := testTheme(t, Light)
	th := base.WithTokens(Tokens{FontSize: -5, Unit: -1, Radius: -2, Density: 40, Contrast: math.NaN(), TypeRatio: math.Inf(1)})
	for name, v := range map[string]float64{
		"FontSize": th.FontSize, "Radius": th.Radius, "ControlHeight": th.ControlHeight,
		"Spacing": th.Spacing, "Padding": th.Padding,
	} {
		if !(v > 0) || math.IsInf(v, 0) {
			t.Errorf("%s = %v", name, v)
		}
	}
	if th.FontSize != 14 || th.Spacing != 8 || th.Radius != 5 {
		t.Errorf("invalid sizes did not fall back to defaults: %v %v %v", th.FontSize, th.Spacing, th.Radius)
	}
	if want := math.Round(14 * 30 / 14 * 1.2); th.ControlHeight != want {
		t.Errorf("density not clamped to 1: height %v, want %v", th.ControlHeight, want)
	}
	if th.Tokens().Density != 1 || th.Tokens().TypeRatio != 0 {
		t.Errorf("stored tokens not clamped: %+v", th.Tokens())
	}
	if th.Type != defaultTypeScale {
		t.Errorf("infinite ratio changed the type scale")
	}
}

// Turning FollowSystem back on after a theme chosen by hand applies the
// desktop's current appearance at the next Frame, not only at the
// desktop's next change (issue #83).
func TestFollowSystemReapplies(t *testing.T) {
	host := newTestHost(200, 100)
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	r.Frame()
	desk := gfx.RGB(200, 40, 120)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark, Accent: desk, HasAccent: true})
	r.Frame()
	if r.Theme().Scheme != Dark || r.Theme().Accent != desk {
		t.Fatalf("following: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	changes := 0
	r.OnThemeChange = func(*Theme) { changes++ }

	// Dark, then Light by hand, as desktop-smoke's buttons do.
	for _, s := range []Scheme{Dark, Light} {
		r.FollowSystem = false
		r.SetTheme(testTheme(t, s))
		r.Frame()
	}
	if r.Theme().Scheme != Light || r.Theme().Accent == desk {
		t.Fatalf("by hand: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	changes = 0
	r.FollowSystem = true
	r.Frame()
	if r.Theme().Scheme != Dark || r.Theme().Accent != desk {
		t.Errorf("Follow desktop kept the hand-picked theme: %v %v", r.Theme().Scheme, r.Theme().Accent)
	}
	if changes != 1 {
		t.Errorf("OnThemeChange called %d times, want 1", changes)
	}
	// It keeps following, and another Frame does not apply it again.
	r.Frame()
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
	if r.Theme().Scheme != Light || r.Theme().Accent != LightPalette.Accent || changes != 2 {
		t.Errorf("after the next desktop change: %v %v (%d changes)", r.Theme().Scheme, r.Theme().Accent, changes)
	}

	// A desktop change seen while off is the one applied when turned on.
	r.FollowSystem = false
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	if r.Theme().Scheme != Light {
		t.Fatal("followed while off")
	}
	r.FollowSystem = true
	r.Frame()
	if r.Theme().Scheme != Dark {
		t.Errorf("change made while off not applied: %v", r.Theme().Scheme)
	}
}
