package main

import (
	"math"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
)

// look is what the visuals show of the sound that is heard now.
type look struct {
	spectrum []float32 // the level of each band, from 0 to 1
	wave     []float32 // the last moment of the sound, from -1 to 1
	bass     float64   // from 0 to 1

	bands []float32 // dB
	last  time.Time
}

func newLook() *look {
	return &look{spectrum: make([]float32, 96), wave: make([]float32, 1024), bands: make([]float32, 96)}
}

// fall makes the bars rise at once and fall slowly, however often a frame is
// drawn.
func (l *look) fall(now time.Time) {
	gone := now.Sub(l.last).Seconds()
	if l.last.IsZero() || gone > 0.25 {
		gone = 1.0 / 60
	}
	l.last = now
	var low float64
	for i, db := range l.bands {
		// -60 dB is the floor. High tones are quieter in music, so they are
		// raised.
		v := (float64(db) + 60 + 18*float64(i)/float64(len(l.bands))) / 60
		v = max(0, min(v, 1))
		l.spectrum[i] = float32(max(v, float64(l.spectrum[i])-1.4*gone))
		if i < len(l.bands)/5 { // up to some 80 Hz
			low = max(low, v)
		}
	}
	l.bass += (low*low - l.bass) * (1 - math.Exp(-gone*12))
}

// ear looks at the sound of a player.
type ear struct {
	tap    atomic.Pointer[dsp.Tap] // of the track that plays; the player sets it
	of     *dsp.Tap                // what spec is for
	spec   *dsp.Spectrum
	window []float32
}

// filter is the Filter of player.Options. It is called on a goroutine of the
// player.
func (e *ear) filter(src audio.Source) audio.Source {
	t, err := dsp.NewTap(src, nil)
	if err != nil {
		return src // without visuals
	}
	e.tap.Store(t)
	return t
}

// listen fills l with the sound up to a frame, or silence if that is negative.
func (e *ear) listen(l *look, end int64) {
	tap := e.tap.Load()
	if tap == nil {
		return
	}
	channels := tap.Format().Channels
	if tap != e.of {
		spec, err := dsp.NewSpectrum(tap.Format(), nil)
		if err != nil {
			return
		}
		e.of, e.spec = tap, spec
		e.window = make([]float32, max(spec.Size(), 2*len(l.wave))*channels)
	}
	clear(e.window)
	if end >= 0 {
		tap.Window(e.window, end)
	}
	e.spec.Bands(l.bands, e.window)

	mono := func(i int) (v float32) {
		for _, x := range e.window[i*channels:][:channels] {
			v += x
		}
		return v / float32(channels)
	}
	// The wave stands still if it begins where it rises through zero.
	at := len(e.window)/channels - 2*len(l.wave)
	for i := range len(l.wave) - 1 {
		if mono(at+i) < 0 && mono(at+i+1) >= 0 {
			at += i + 1
			break
		}
	}
	for i := range l.wave {
		l.wave[i] = mono(at + i)
	}
}

// pretend fills l with a made-up tune, for a window without a file.
func pretend(l *look, t float64) {
	beat := math.Exp(-5 * math.Mod(t, 0.5)) // 120 a minute
	for i := range l.bands {
		x := float64(i) / float64(len(l.bands))
		v := beat * math.Exp(-60*(x-0.12)*(x-0.12))
		for k := range 4 {
			f := float64(k)
			at := 0.3 + 0.16*f + 0.06*math.Sin(t*(0.7+0.3*f)+f)
			v += (0.45 + 0.3*math.Sin(t*(2.1+f))) * math.Exp(-900*(x-at)*(x-at))
		}
		l.bands[i] = float32(-60 + 50*min(v, 1))
	}
	for i := range l.wave {
		x := float64(i) / float64(len(l.wave)) * 2 * math.Pi
		l.wave[i] = float32((0.25+0.35*beat)*math.Sin(3*x) + 0.15*math.Sin(7*x+t*2) + 0.08*math.Sin(19*x-t*3))
	}
}
