package widgettest_test

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// TestFormApp is the form app of the package example as a test, with a
// golden image of the filled-in form.
func TestFormApp(t *testing.T) {
	f := newSignupForm()
	h := widgettest.New(t, f.root, &widgettest.Options{Width: 400, Height: 300})

	name := h.Find(a11y.RoleTextField, "Name")
	if d := name.Description(); d != "Your name" {
		t.Errorf("placeholder is the description: got %q", d)
	}
	name.Type("Ada Lovelace")
	if got := name.Text(); got != "Ada Lovelace" {
		t.Fatalf("name = %q", got)
	}
	if !name.Focused() || h.Focused().ID() != name.ID() {
		t.Fatal("name field should have the focus")
	}
	if spec, on := h.TextInput(); !on || spec.CaretH == 0 || spec.Surrounding != "Ada Lovelace" {
		t.Errorf("text input = %+v, %v; want on with a caret", spec, on)
	}
	// Shift+Home selects the whole line.
	h.Press(window.KeyHome, window.ModShift)
	if s, e := name.Selection(); s != 0 || e != len("Ada Lovelace") {
		t.Errorf("selection = %d..%d", s, e)
	}
	h.Type("Ada")
	box := h.Find(a11y.RoleCheckBox, "Send me the newsletter")
	box.Click()
	box.Click() // a second click is not a double click
	box.Click()
	if !box.Checked() || !f.news.Checked() {
		t.Fatal("checkbox should be checked after three clicks")
	}
	if w, ok := box.Widget().(*widget.Checkbox); !ok || w != f.news {
		t.Fatalf("Widget = %T, want the checkbox", box.Widget())
	}
	h.Find(a11y.RoleButton, "Sign up").Click()
	if got := f.status.Text(); got != "Welcome, Ada (newsletter: true)" {
		t.Fatalf("status = %q", got)
	}
	h.Golden(filepath.Join("testdata", "form.png"), widgettest.Tolerance{Channel: 8, Pixels: 40})
}

// The harness theme draws the same pixels on every system: stem
// darkening, which the text renderer turns off on macOS only, is off.
func TestThemeSamePixelsEverywhere(t *testing.T) {
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	if !th.NoStemDarkening || th.NoTextGamma {
		t.Errorf("NoStemDarkening = %v, NoTextGamma = %v; want true, false", th.NoStemDarkening, th.NoTextGamma)
	}
}

func TestIMEAndDoubleClick(t *testing.T) {
	field := widget.NewTextField("")
	h := widgettest.New(t, widget.Column(field), &widgettest.Options{Width: 300, Height: 80})
	e := h.Find(a11y.RoleTextField, "")
	e.Focus()
	h.IME(window.IMEEvent{Preedit: "にほ", CursorBegin: -1, CursorEnd: -1})
	h.IME(window.IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1})
	h.Type(" go")
	if got := e.Text(); got != "日本 go" {
		t.Fatalf("text = %q", got)
	}
	if c := e.Caret(); c != len("日本 go") {
		t.Errorf("caret = %d", c)
	}
	// Double-clicking the last word selects it.
	b := e.Bounds()
	h.Press(window.KeyEnd, 0)
	caret := field.CaretRect()
	h.DoubleClick(caret.X-4, b.Y+b.H/2)
	if s, end := e.Selection(); s != len("日本 ") || end != len("日本 go") {
		t.Errorf("selection after double click = %d..%d", s, end)
	}
}

func TestDragScrollAndSettle(t *testing.T) {
	sl := widget.NewSlider(0, 100, 0, nil)
	items := make([]widget.Widget, 60)
	for i := range items {
		items[i] = widget.NewLabel(fmt.Sprintf("row %d", i))
	}
	sv := widget.NewScrollView(widget.Column(items...))
	sv.Grow = 1
	h := widgettest.New(t, widget.Column(sl, sv), &widgettest.Options{Width: 300, Height: 200})

	s := h.Find(a11y.RoleSlider, "")
	b := s.Bounds()
	h.Drag(b.X+2, b.Y+b.H/2, b.X+b.W+20, b.Y+b.H/2, 5)
	if v := s.Value(); v != 100 {
		t.Errorf("slider after drag to the end = %v", v)
	}
	vb := h.Find(a11y.RoleLabel, "row 1").Bounds()
	h.Scroll(vb.X+5, vb.Y+5, 0, 5)
	if !h.Settle(0) {
		t.Fatal("did not settle")
	}
	if sv.Offset().Y <= 0 {
		t.Errorf("scroll offset = %v", sv.Offset())
	}
	if !h.Find(a11y.RoleLabel, "row 0").Has(a11y.Offscreen) {
		t.Error("row 0 should be scrolled out of view")
	}
}

func TestPixelsAndScale(t *testing.T) {
	h := widgettest.New(t, nil, &widgettest.Options{Width: 50, Height: 40, Scale: 2})
	img := h.Image()
	if img.Bounds() != image.Rect(0, 0, 100, 80) {
		t.Fatalf("image bounds = %v", img.Bounds())
	}
	bg := h.Root().Theme().Window
	if got := h.Pixel(25, 20); got != (color.RGBA{bg.R, bg.G, bg.B, 255}) {
		t.Errorf("background pixel = %v, theme window colour %v", got, bg)
	}
	h.Resize(60, 30)
	if w, ht := h.Size(); w != 60 || ht != 30 || h.Image().Bounds().Dx() != 120 {
		t.Errorf("after Resize: size %dx%d, image %v", w, ht, h.Image().Bounds())
	}
}

func TestClockAndToast(t *testing.T) {
	start := time.Date(2030, 5, 1, 12, 0, 0, 0, time.UTC)
	h := widgettest.New(t, widget.NewLabel("x"), &widgettest.Options{Start: start})
	h.Root().ShowToast(widget.Toast{Text: "Saved"})
	h.Frame()
	if len(h.FindAll(a11y.RoleAlert, "")) != 1 {
		t.Fatal("toast not shown")
	}
	h.Advance(30 * time.Second)
	if n := len(h.FindAll(a11y.RoleAlert, "")); n != 0 {
		t.Errorf("toast still shown after 30 s of fake time (%d)", n)
	}
	if got := h.Now().Sub(start); got != 30*time.Second {
		t.Errorf("clock moved %v", got)
	}
}

func TestFindFailures(t *testing.T) {
	h := widgettest.New(t, widget.Column(widget.NewButton("A", nil), widget.NewButton("A", nil)), nil)
	for _, c := range []struct{ name, want string }{{"A", "2 of"}, {"B", "no "}} {
		ft := &fatalTB{TB: t}
		func() {
			defer func() { _ = recover() }()
			// Find on a harness bound to ft: rebuild with ft.
			h2 := widgettest.New(ft, h.Root().Content(), nil)
			h2.Find(a11y.RoleButton, c.name)
		}()
		if !strings.Contains(ft.msg, c.want) {
			t.Errorf("Find(%q) failure = %q, want %q", c.name, ft.msg, c.want)
		}
	}
	if h.Focused() != nil {
		t.Error("nothing should be focused")
	}
}

// fatalTB records the first Fatalf and stops the call with a panic.
type fatalTB struct {
	testing.TB
	msg string
}

func (f *fatalTB) Helper() {}
func (f *fatalTB) Fatalf(format string, a ...any) {
	f.msg = fmt.Sprintf(format, a...)
	panic(f)
}

func TestCompare(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 4, 4))
	b := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if err := widgettest.Compare(a, b, widgettest.Tolerance{}); err != nil {
		t.Fatal(err)
	}
	b.SetRGBA(1, 2, color.RGBA{10, 0, 0, 0})
	b.SetRGBA(3, 3, color.RGBA{3, 0, 0, 0})
	if err := widgettest.Compare(a, b, widgettest.Tolerance{}); err == nil || !strings.Contains(err.Error(), "2 pixels") || !strings.Contains(err.Error(), "at 1,2") {
		t.Errorf("exact: %v", err)
	}
	if err := widgettest.Compare(a, b, widgettest.Tolerance{Channel: 3, Pixels: 1}); err != nil {
		t.Errorf("tolerant: %v", err)
	}
	if err := widgettest.Compare(a, image.NewRGBA(image.Rect(0, 0, 4, 5)), widgettest.Tolerance{Pixels: 100}); err == nil {
		t.Error("sizes differ")
	}
}

func TestGoldenUpdate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "g.png")
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	img.SetRGBA(1, 1, color.RGBA{200, 100, 50, 255})
	t.Setenv(widgettest.UpdateEnv, "1")
	widgettest.Golden(t, img, path, widgettest.Tolerance{})
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv(widgettest.UpdateEnv, "")
	widgettest.Golden(t, img, path, widgettest.Tolerance{})
}

func TestLocale(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de")
	h := widgettest.New(t, nil, nil)
	if got := h.Root().Locale().Region; got != "US" {
		t.Errorf("default locale region = %q, want US whatever the environment", got)
	}
	if got := h.Root().Strings().Cancel; got != "Cancel" {
		t.Errorf("default text %q, want English whatever the environment", got)
	}
	h = widgettest.New(t, nil, &widgettest.Options{Locale: "fr-CA"})
	if got := h.Root().Locale().Language; got != "fr" {
		t.Errorf("locale = %q", got)
	}
	if got := h.Root().Strings().Cancel; got != "Annuler" {
		t.Errorf("fr-CA text %q", got)
	}
}

// An animation that changes nothing on the screen yet is no reason to stop.
func TestSettleTween(t *testing.T) {
	l := widget.NewLabel("0")
	h := widgettest.New(t, l, nil)
	ended := false
	h.Root().Tween(300*time.Millisecond, nil, func(v float64) {
		if v == 1 {
			ended = true
			l.SetText("done")
		}
	})
	h.Frame() // as after any h.Click that started it
	if idle := h.Settle(0); idle && !ended {
		t.Errorf("Settle says idle after %v, with the Tween still running", h.Now().Sub(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	}
}
