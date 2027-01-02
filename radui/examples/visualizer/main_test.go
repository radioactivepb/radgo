package main

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func open(t *testing.T, w, h int) (*widgettest.Harness, *app) {
	t.Helper()
	hs := widgettest.New(t, widget.Column(), &widgettest.Options{Width: w, Height: h})
	a := newApp(hs.Root(), visuals)
	t.Cleanup(a.close)
	hs.Root().SetContent(a)
	hs.Frame()
	return hs, a
}

// Each visual moves. With VISUALIZER_PICTURES set to a folder, the windows go
// there to be looked at.
func TestVisuals(t *testing.T) {
	folder := os.Getenv("VISUALIZER_PICTURES")
	w, h, d := 240, 160, time.Second/2
	if folder != "" {
		w, h, d = 960, 600, 4*time.Second
	}
	hs, a := open(t, w, h)
	for i, v := range visuals {
		if a.choice.Selected() != i {
			t.Fatalf("visual %d is shown, not %d", a.choice.Selected(), i)
		}
		hs.Advance(d)
		before := bytes.Clone(hs.Image().Pix)
		hs.Advance(time.Second / 10)
		if bytes.Equal(before, hs.Image().Pix) {
			t.Errorf("%s doesn't move", v.name)
		}
		if folder != "" {
			f, err := os.Create(filepath.Join(folder, v.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, hs.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		hs.Press(window.KeyDown, 0)
	}
	if a.choice.Selected() != 0 {
		t.Error("the last isn't followed by the first")
	}
	hs.Press(window.KeySpace, 0)
	hs.Frame()
	before := bytes.Clone(hs.Image().Pix)
	hs.Advance(time.Second / 2)
	if !bytes.Equal(before, hs.Image().Pix) || hs.Find(a11y.RoleButton, "Play") == nil {
		t.Error("the space bar doesn't stop it")
	}
}

// A tone shows in its band, and as a wave that stands still.
func TestListen(t *testing.T) {
	const rate = 48000
	var file bytes.Buffer
	w, err := wav.NewWriter(&file, audio.Format{SampleRate: rate, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, nil)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float32, 2*rate)
	for i := range rate {
		v := float32(0.8 * math.Sin(2*math.Pi*1000*float64(i)/rate))
		samples[2*i], samples[2*i+1] = v, v
	}
	if err := w.WriteFloat32(samples); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := wav.NewReader(bytes.NewReader(file.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	e, l := &ear{}, newLook()
	src := e.filter(r)
	buf := make([]float32, 2*rate/2)
	for n := 0; n < len(buf); {
		k, err := src.ReadFloat32(buf[n:])
		if err != nil {
			t.Fatal(err)
		}
		n += k
	}
	for _, end := range []int64{rate/4 + 7, rate/4 + 31} {
		e.listen(l, end)
		l.fall(time.Unix(1, 0))
		best := 0
		for i, v := range l.spectrum {
			if v > l.spectrum[best] {
				best = i
			}
		}
		// 1000 Hz lies 5.64 of the 9.97 octaves above 20 Hz.
		if want := int(5.644 / 9.966 * float64(len(l.spectrum))); best < want-1 || best > want+1 {
			t.Errorf("the tone is in band %d, not %d", best, want)
		}
		if l.wave[0] < 0 || l.wave[0] > 0.11 || l.wave[12] < 0.75 {
			t.Errorf("the wave begins with %.2f and has %.2f at its top", l.wave[0], l.wave[12])
		}
	}
	e.listen(l, -1)
	for _, v := range l.wave {
		if v != 0 {
			t.Fatal("silence has a wave")
		}
	}
}
