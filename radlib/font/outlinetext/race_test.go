package outlinetext

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// raceTexts are several lines of plotted text, so one Recognize call feeds
// its worker pool more than one job.
var raceTexts = []struct {
	s  string
	a  float64
	at drawing.Point
}{
	{"TB6-L1 F1-2", 0, drawing.Point{X: 100, Y: 50}},
	{"THERMOSTAT SET TO 80°F", 0, drawing.Point{X: 100, Y: 90}},
	{"SOV12", math.Pi / 2, drawing.Point{X: 20, Y: 200}},
	{"1.2KΩ 20W", 0, drawing.Point{X: 300, Y: 300}},
}

func racePage(t *testing.T) []Poly {
	var polys []Poly
	for _, c := range raceTexts {
		for _, p := range outline(t, c.s, 5, c.a, c.at) {
			p.Tag = len(polys)
			polys = append(polys, p)
		}
	}
	return polys
}

func runTexts(runs []Run) []string {
	var s []string
	for _, r := range runs {
		s = append(s, r.Text())
	}
	slices.Sort(s)
	return s
}

// TestConcurrentRecognize runs Recognize on one shared Recognizer from
// several goroutines at once (Recognizer is documented safe for
// concurrent use; its faces and templates are shared by every call and
// by each call's worker pool).
func TestConcurrentRecognize(t *testing.T) {
	polys := racePage(t)
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	want, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	wantTexts := runTexts(want)
	if len(wantTexts) != len(raceTexts) {
		t.Fatalf("sequential read %q", wantTexts)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 3; n++ {
				runs, err := rz.Recognize(polys)
				if err != nil {
					errs <- err.Error()
					return
				}
				if got := runTexts(runs); !slices.Equal(got, wantTexts) {
					errs <- fmt.Sprintf("got %q, want %q", got, wantTexts)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("concurrent Recognize: %s", e)
	}
}

// TestConcurrentNewSharedFonts is the way a converting app uses the package: a
// new Recognizer per page, each given the same Regular and Bold font
// bytes (read once and kept). New must not write to the caller's font
// data, so recognisers built from shared bytes on several goroutines do
// not race.
func TestConcurrentNewSharedFonts(t *testing.T) {
	polys := racePage(t)
	reg, bld := regularTTF, boldTTF
	opt := Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, Regular: reg, Bold: bld, NoSystemFonts: true}
	rz, err := New(&opt)
	if err != nil {
		t.Fatal(err)
	}
	want, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	wantTexts := runTexts(want)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o := opt // each page passes its own Options
			rz, err := New(&o)
			if err != nil {
				errs <- err
				return
			}
			runs, err := rz.Recognize(polys)
			if err != nil {
				errs <- err
				return
			}
			if got := runTexts(runs); !slices.Equal(got, wantTexts) {
				errs <- errors.New("results differ from the sequential read")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestCancelRacesWorkers cancels RecognizeContext calls on a shared
// Recognizer while their worker pools run, alongside calls that finish.
func TestCancelRacesWorkers(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	junk := hostile(3000)
	page := racePage(t)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			if g%2 == 0 {
				go cancel()
				runs, err := rz.RecognizeContext(ctx, junk)
				if err != nil && (!errors.Is(err, context.Canceled) || runs != nil) {
					t.Errorf("cancelled call: %d runs, %v", len(runs), err)
				}
				return
			}
			defer cancel()
			if _, err := rz.RecognizeContext(ctx, page); err != nil {
				t.Errorf("uncancelled call: %v", err)
			}
		}(g)
	}
	wg.Wait()
}
