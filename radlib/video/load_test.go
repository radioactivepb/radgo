package video

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

type recordingCanvas struct {
	*gfx.Surface
	draws int
}

func (c *recordingCanvas) DrawImage(*gfx.Surface, gfx.Rect) { c.draws++ }

func TestDrawUnavailablePlanes(t *testing.T) {
	for _, err := range []error{errors.New("load failed"), nil} {
		c := &recordingCanvas{Surface: gfx.NewSurface(4, 4)}
		f := &Frame{Width: 4, Height: 4, Format: I420, OnLoad: func(*Frame) error { return err }}
		f.Draw(c, gfx.Rect{W: 4, H: 4})
		if c.draws != 0 {
			t.Errorf("load error %v: drew %d images without valid planes", err, c.draws)
		}
	}
}
