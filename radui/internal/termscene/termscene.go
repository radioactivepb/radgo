// Package termscene draws what a terminal emulator draws, on any
// gfx.Canvas: a grid full of small text, colour emoji, box drawing,
// inline images, a translucent window and rounded panels with shadows.
// The scenes are for tests that draw on two canvases and compare the
// pictures, such as the GPU renderer's against the CPU's (#37). They come
// from RadTerm, whose own GPU renderer is tested this way.
//
//	scenes, err := termscene.All()
//	if err != nil {
//		t.Fatal(err)
//	}
//	for _, sc := range scenes {
//		s := gfx.NewSurface(sc.W, sc.H)
//		sc.Draw(s)
//		// draw it on the other canvas too, and compare
//	}
//
// Everything a scene needs is in the repo (package testfont and testdata),
// and a scene looks the same on every system: the text effects that differ
// between them are off.
//
// A scene draws every pixel of its canvas, whatever was there, through
// Canvas methods only. It never resets the clip, so a test can redraw a
// part of it as an app redraws damage: Save, ClipRect, Draw, Restore must
// give the pixels that drawing all of it gives.
//
// Tests only: nothing outside _test.go files may import this package. It
// depends on gfx, text and testfont alone, so that the tests of a package
// that window or widget uses can import it too.
package termscene

import (
	"embed"
	"fmt"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
)

//go:embed testdata/*.ttf
var files embed.FS

// Scene is one picture.
type Scene struct {
	// Name is the scene's name, with "@" and the scale after it at scales
	// other than 1: "text", "text@1.5".
	Name string
	// W and H are the size of the canvas it is made for, in pixels.
	W, H int
	// Draw draws the scene. Drawing again gives the same picture. Glyph
	// masks and images are made once and used again by later calls, and
	// by the other scenes of the same All, as an app's frames do.
	Draw func(c gfx.Canvas)
}

// kit is what the scenes of one All share.
type kit struct {
	text       *text.Renderer
	mono, ui   []*text.Font
	colr, cbdt *text.Font
	masks      map[boxKey]*gfx.Mask
	photo      *gfx.Surface
	sprite     *gfx.Surface
}

// All returns the scenes, each at scale 1 and at scale 1.5, where cells and
// rules are not whole multiples of those at scale 1. The scenes share their
// caches: use those of one All from one goroutine.
func All() ([]Scene, error) {
	fonts, err := testfont.Fonts()
	if err != nil {
		return nil, fmt.Errorf("termscene: %w", err)
	}
	k := &kit{
		text:   text.NewRenderer(),
		mono:   fonts.Mono,
		ui:     fonts.Regular,
		masks:  map[boxKey]*gfx.Mask{},
		photo:  photo(160, 100),
		sprite: sprite(),
	}
	k.text.NoGamma, k.text.NoStemDarkening = true, true
	for _, f := range []struct {
		to   **text.Font
		name string
	}{
		{&k.colr, "NotoColorEmojiCOLR.subset.ttf"},
		{&k.cbdt, "NotoColorEmojiCBDT.subset.ttf"},
	} {
		b, err := files.ReadFile("testdata/" + f.name)
		if err != nil {
			return nil, fmt.Errorf("termscene: %w", err)
		}
		if *f.to, err = text.Parse(b); err != nil {
			return nil, fmt.Errorf("termscene: %s: %w", f.name, err)
		}
	}
	var out []Scene
	for _, sc := range []struct {
		name string
		w, h int // at scale 1
		draw func(*pen)
	}{
		{"text", 800, 480, drawText},
		{"emoji", 480, 240, drawEmoji},
		{"boxes", 600, 320, drawBoxes},
		{"images", 640, 384, drawImages},
		{"image-changes", 320, 128, drawImageChanges},
		{"translucent", 480, 240, drawTranslucent},
		{"panels", 640, 400, drawPanels},
	} {
		for _, scale := range []float64{1, 1.5} {
			s := Scene{Name: sc.name, W: int(float64(sc.w) * scale), H: int(float64(sc.h) * scale)}
			if scale != 1 {
				s.Name = fmt.Sprintf("%s@%g", sc.name, scale)
			}
			s.Draw = func(c gfx.Canvas) {
				p := newPen(k, c, s.W, s.H, scale)
				c.Save()
				defer c.Restore()
				sc.draw(p)
			}
			out = append(out, s)
		}
	}
	return out, nil
}
