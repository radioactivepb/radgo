package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/window"
)

const goSample = `package main

import "fmt"

// Greet says hello to everyone in names.
func Greet(names ...string) {
	for i, n := range names {
		fmt.Printf("%d: hello, %s!\n", i+1, n)
	}
}
`

// morePage shows the widgets the other pages do not: an inline calendar
// and colour picker, images and stacks, a tab bar, popovers, dialogs and
// a syntax-highlighted code editor. It returns a hook for theme changes
// (the code colours follow light and dark).
func morePage(root *widget.Root, say func(string)) (widget.Widget, func(*widget.Theme)) {
	cal := widget.NewCalendar(time.Now(), func(d time.Time) { say("Calendar: " + d.Format(time.DateOnly)) })
	picker := widget.NewColorPicker(gfx.RGB(0, 150, 136), func(c gfx.Color) {
		say(fmt.Sprintf("Picked #%02x%02x%02x", c.R, c.G, c.B))
	})

	// An image made in code, and a stack putting a badge over it.
	img := widget.NewImage(swirl(96))
	badge := widget.NewLabel(" 3 ")
	badge.SetThemeFunc(func(t *widget.Theme) *widget.Theme { c := *t; c.FontSize = t.TypeSize(widget.TypeCaption); return &c })
	badgeBox := newPill(badge)
	badgeBox.AlignSelf = widget.AlignEnd
	stack := widget.WithSize(widget.NewStack(img, badgeBox), 96, 96)

	// A tab bar on its own, as editors use it.
	tabs := widget.NewTabBar()
	for _, s := range []string{"main.go", "README.md", "notes.txt"} {
		tabs.Add(s)
	}
	tabs.SetModified(1, true)
	tabs.OnSelect = func(i int) { tabs.Select(i); say("Tab: " + tabs.Title(i)) }
	tabs.OnClose = func(i int) { say("Close: " + tabs.Title(i)); tabs.Remove(i) }
	n := 0
	addTab := widget.NewIconButton(icon.Add, "New tab", func() {
		n++
		tabs.Select(tabs.Add(fmt.Sprintf("untitled %d", n)))
	})

	// Popovers and dialogs.
	popBtn := widget.NewButton("Popover", nil)
	popBtn.OnClick = func() {
		popBtn.ShowPopover(widget.Column(
			widget.NewHeading("Popover"),
			widget.NewParagraph("Any widgets, anchored to the button."),
			widget.NewSwitch("Notifications", nil),
		).WithPadding(widget.Pad(12)), window.PopupBelow, nil)
	}
	prompt := widget.NewButton("Prompt…", func() {
		root.Prompt("Rename", "New name for the file:", "notes.txt", "Rename", func(s string, ok bool) {
			say(fmt.Sprint("Prompt: ", s, " ", ok))
		})
	})
	confirm := widget.NewButton("Confirm…", func() {
		root.Confirm("Delete note?", "This cannot be undone.", "Delete", "", func(ok bool) {
			say(fmt.Sprint("Confirm: ", ok))
		})
	})
	// Dialogs in windows of their own (Root.DialogWindows): they can be
	// moved off the window and be bigger than it.
	inWindows := widget.NewSwitch("Dialogs in windows", func(on bool) { root.DialogWindows = on })
	// On macOS those windows can be sheets (Root.DialogSheets).
	asSheets := widget.NewSwitch("As sheets (macOS)", func(on bool) { root.DialogSheets = on })
	custom := widget.NewButton("Custom dialog…", nil)
	custom.OnClick = func() {
		size := widget.NewSlider(8, 32, 14, nil)
		d := widget.NewDialog("Text size", widget.Column(widget.NewParagraph("A dialog is any widget tree with buttons."), size))
		d.AddCancelButton("", nil) // Escape cancels too
		d.AddButton("Apply", widget.ButtonPrimary, func() bool { say(fmt.Sprint("Size: ", int(size.Value()))); return true })
		root.ShowDialog(d)
	}

	// Code with syntax highlighting.
	code := widget.NewTextArea()
	code.SetMono(true)
	code.SetText(goSample)
	hl := syntax.New(grammars.Grammar("go"), themes.LightPlus())
	code.SetStyler(hl)
	onTheme := func(t *widget.Theme) {
		hl.SetTheme(themes.ForMode(t.Scheme == widget.Dark))
		code.Restyle()
	}

	page := widget.Column(
		widget.NewHeading("Pickers"),
		widget.Row(cal, picker).WithGap(24),
		widget.NewSeparator(),
		widget.NewHeading("Images and stacks"),
		widget.Row(stack, widget.Grow(widget.NewParagraph("An image drawn in code, with a badge stacked on top. Stack shows its children over each other; AlignSelf places each one."), 1)).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		widget.NewHeading("Tab bar"),
		widget.Row(widget.Grow(tabs, 1), addTab).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		widget.NewHeading("Popovers and dialogs"),
		widget.Row(popBtn, prompt, confirm, custom).WithAlign(widget.AlignCenter),
		widget.Row(inWindows, asSheets).WithAlign(widget.AlignCenter),
		widget.NewSeparator(),
		widget.NewHeading("Code"),
		widget.WithSize(code, 0, 200),
	).WithPadding(widget.Pad(16)).WithAlign(widget.AlignStretch)
	return widget.NewScrollView(page), onTheme
}

// pill draws its child on an accent-coloured rounded background: a
// small custom container.
type pill struct {
	widget.Base
	child *widget.Label
}

func newPill(child *widget.Label) *pill {
	p := &pill{child: child}
	p.SetChildren(child)
	return p
}

func (p *pill) Measure(c widget.Constraints) widget.Size {
	s := widget.MeasureChild(p.child, widget.Loose(widget.Size{W: c.MaxW, H: c.MaxH}))
	return widget.Size{W: s.W + 8, H: s.H + 4}
}

func (p *pill) Arrange() {
	r := p.Bounds()
	p.child.SetRect(gfx.Rect{X: r.X + 4, Y: r.Y + 2, W: r.W - 8, H: r.H - 4})
}

func (p *pill) Paint(pt *widget.Painter) {
	t := p.Theme()
	p.child.Color = t.AccentText
	pt.FillRound(p.Bounds(), p.Bounds().H/2, t.Accent)
}

// swirl draws a colourful test image of side n.
func swirl(n int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	c := float64(n) / 2
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-c, float64(y)-c
			a := math.Atan2(dy, dx) + math.Hypot(dx, dy)/12
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(128 + 127*math.Sin(a)),
				G: uint8(128 + 127*math.Sin(a+2.1)),
				B: uint8(128 + 127*math.Sin(a+4.2)),
				A: 255,
			})
		}
	}
	return img
}
