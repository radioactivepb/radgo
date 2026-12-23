package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// dndSection shows drag and drop: a zone that lists the types a drag
// offers and takes files, links, HTML, images, RTF and text from other
// apps, and chips that drag text, a file, a link, HTML or an image out
// of the app.
func dndSection(say func(string)) widget.Widget {
	zone := newDropZone(say)
	text := newDragChip("Drag text out", func() map[string][]byte {
		return map[string][]byte{"text/plain;charset=utf-8": []byte("Hello from radui")}
	}, say)
	file := newDragChip("Drag a file out", func() map[string][]byte {
		p := filepath.Join(os.TempDir(), "radui-drag.txt")
		if err := os.WriteFile(p, []byte("A file dragged out of the radui widgets example.\n"), 0o644); err != nil {
			say("Drag: " + err.Error())
			return nil
		}
		return map[string][]byte{"text/uri-list": []byte(fileURI(p) + "\r\n")}
	}, say)
	link := newDragChip("Drag a link out", func() map[string][]byte {
		return map[string][]byte{"text/uri-list": []byte("https://example.com/\r\n")}
	}, say)
	html := newDragChip("Drag HTML out", func() map[string][]byte {
		return map[string][]byte{
			"text/html":                []byte("<p>Hello from <b>radui</b></p>"),
			"text/plain;charset=utf-8": []byte("Hello from radui"),
		}
	}, say)
	img := newDragChip("Drag an image out", func() map[string][]byte {
		return map[string][]byte{"image/png": dragImage()}
	}, say)
	return widget.Column(
		widget.NewHeading("Drag and drop"),
		zone,
		widget.Row(text, file, link),
		widget.Row(html, img),
	).WithAlign(widget.AlignStretch)
}

// fileURI makes a file URI from an absolute path.
func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if runtime.GOOS == "windows" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// dragImage is a small PNG: a blue square with a white diagonal.
func dragImage() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			c := color.NRGBA{R: 40, G: 90, B: 200, A: 255}
			if x == y {
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// dropZone lists the types a drag offers, takes files (as a list),
// HTML, images, RTF and text, and highlights while a drag it would take
// is over it.
type dropZone struct {
	widget.Base
	label   *widget.Label
	say     func(string)
	offered string // the types of the drag over the zone, as last said
	taken   bool   // the zone takes one of them
}

const dropZoneText = "Drop files, links, HTML, images or text here"

func newDropZone(say func(string)) *dropZone {
	z := &dropZone{label: widget.NewLabel(dropZoneText), say: say}
	z.SetChildren(z.label)
	return z
}

func (z *dropZone) Measure(c widget.Constraints) widget.Size {
	s := widget.MeasureChild(z.label, widget.Loose(widget.Size{W: c.MaxW - 24, H: c.MaxH}))
	return widget.Size{W: max(s.W+24, 240), H: max(s.H+24, 72)}
}

func (z *dropZone) Arrange() {
	r := z.Bounds()
	z.label.SetRect(gfx.Rect{X: 12, Y: 12, W: r.W - 24, H: r.H - 24})
}

func (z *dropZone) Paint(pt *widget.Painter) {
	t := z.Theme()
	c := t.Border
	if r := z.Root(); r != nil {
		if r.DropTarget() == widget.Widget(z) {
			c = t.Accent
			pt.FillRound(z.Bounds(), 8, t.Accent.WithAlpha(40))
		} else if z.taken {
			// The Root repaints its last target when a drag it took left
			// or its drop failed; Drop has cleared taken after a drop.
			r.Post(z.reset)
		}
	}
	pt.StrokeRound(z.Bounds(), 8, 2, c)
}

func (z *dropZone) Event(widget.Event) bool { return false }

// reset shows the first text again, unless a drag has come back.
func (z *dropZone) reset() {
	if r := z.Root(); z.taken && r != nil && r.DropTarget() != widget.Widget(z) {
		z.taken, z.offered = false, ""
		z.label.SetText(dropZoneText)
		z.Invalidate()
	}
}

// AcceptDrop shows the offered types and takes the richest it knows:
// an image, then HTML, a file or link list, RTF and text. A browser
// offers an image with its link and HTML, and selected text as HTML.
func (z *dropZone) AcceptDrop(mimes []string, _ gfx.Point) string {
	if o := strings.Join(mimes, ", "); o != z.offered {
		z.offered = o
		z.label.SetText("Offered: " + o)
		z.Invalidate()
	}
	for _, want := range []string{"image/png", "text/html", "text/uri-list", "text/rtf", "text/plain;charset=utf-8", "text/plain"} {
		for _, m := range mimes {
			if m == want {
				z.taken = true
				return m
			}
		}
	}
	z.taken = false
	return ""
}

func (z *dropZone) Drop(mime string, data []byte, _ gfx.Point) {
	z.taken, z.offered = false, ""
	s := strings.TrimSpace(string(data))
	switch mime {
	case "text/uri-list":
		n := len(strings.Fields(s))
		s = fmt.Sprintf("%d file(s) or link(s):\n%s", n, s)
	case "image/png":
		if c, err := png.DecodeConfig(bytes.NewReader(data)); err == nil {
			s = fmt.Sprintf("A PNG image, %d x %d pixels, %d bytes", c.Width, c.Height, len(data))
		} else {
			s = fmt.Sprintf("image/png that does not decode (%d bytes): %v", len(data), err)
		}
	case "text/html", "text/rtf":
		s = mime + ":\n" + s
	}
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	z.label.SetText(s)
	z.say("Dropped " + mime)
	z.Invalidate()
}

// dragChip starts a drag of data() when the pointer moves a few pixels
// with the button held.
type dragChip struct {
	widget.Base
	label *widget.Label
	data  func() map[string][]byte
	say   func(string)
	down  gfx.Point
	tried bool // StartDrag was called for this press
}

func newDragChip(text string, data func() map[string][]byte, say func(string)) *dragChip {
	c := &dragChip{label: widget.NewLabel(text), data: data, say: say}
	c.SetChildren(c.label)
	return c
}

func (c *dragChip) Measure(cs widget.Constraints) widget.Size {
	s := widget.MeasureChild(c.label, widget.Loose(widget.Size{W: cs.MaxW, H: cs.MaxH}))
	return widget.Size{W: s.W + 24, H: s.H + 12}
}

func (c *dragChip) Arrange() {
	r := c.Bounds()
	c.label.SetRect(gfx.Rect{X: 12, Y: 6, W: r.W - 24, H: r.H - 12})
}

func (c *dragChip) Paint(pt *widget.Painter) {
	t := c.Theme()
	pt.FillRound(c.Bounds(), c.Bounds().H/2, t.Accent.WithAlpha(60))
}

func (c *dragChip) Event(e widget.Event) bool {
	p, ok := e.(*widget.PointerEvent)
	if !ok {
		return false
	}
	switch p.Kind {
	case widget.PointerDown:
		c.down, c.tried = p.Pos, false
		return true
	case widget.PointerMove:
		if c.Pressed() && !c.tried && (abs(p.Pos.X-c.down.X) > 4 || abs(p.Pos.Y-c.down.Y) > 4) {
			c.tried = true
			if d := c.data(); d != nil && c.Root() != nil {
				c.say(fmt.Sprint("Drag started: ", c.Root().StartDrag(d)))
			}
		}
		return true
	}
	return false
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
