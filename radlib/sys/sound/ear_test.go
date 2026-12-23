package sound

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// notes is a stereo source of soft sine notes. Each has its own length,
// and a level for each side.
type notes struct {
	list []note
	i    int // in list
	at   int // frames of list[i] done
}

type note struct {
	hz, left, right float64
	seconds         float64
}

const earRate = 44100

func (s *notes) Format() audio.Format { return audio.Format{SampleRate: earRate, Channels: 2} }

func (s *notes) ReadFloat32(p []float32) (int, error) {
	n := 0
	for ; n+2 <= len(p) && s.i < len(s.list); n += 2 {
		k := s.list[s.i]
		size := int(k.seconds * earRate)
		t := float64(s.at) / earRate
		// 20 ms in and out, so that the notes themselves have no click.
		edge := min(1, t/0.02, float64(size-s.at)/earRate/0.02)
		v := 0.2 * edge * math.Sin(2*math.Pi*k.hz*t)
		p[n], p[n+1] = float32(v*k.left), float32(v*k.right)
		if s.at++; s.at >= size {
			s.i, s.at = s.i+1, 0
		}
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// TestEar is for a person with ears, about a minute long. It says what
// should be heard:
//
//	RADLIB_SOUND_LIVE=ear go test ./radlib/sys/sound -run Ear -v -count=1
func TestEar(t *testing.T) {
	if os.Getenv("RADLIB_SOUND_LIVE") != "ear" {
		t.Skip("RADLIB_SOUND_LIVE is not ear")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	devices, err := Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		fmt.Printf("device: %q, default %v, %d Hz, %d channels\n", d.Name, d.Default, d.SampleRate, d.Channels)
	}
	step := func(text string, during func(p *Player), list ...note) {
		t.Helper()
		fmt.Println("\n" + text)
		time.Sleep(1500 * time.Millisecond) // time to read it
		p, err := Play(ctx, &notes{list: list}, &PlayOptions{Options: Options{Name: "radgo sound check"}})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if during != nil {
			during(p)
		}
		if err := p.Wait(ctx); err != nil {
			t.Fatal(err)
		}
		if n := p.Underruns(); n > 0 {
			fmt.Printf("   (the sound had %d gaps)\n", n)
		}
	}
	step("1. A low note on the LEFT, then a high note on the RIGHT.", nil,
		note{330, 1, 0, 1.5}, note{660, 0, 1, 1.5})

	scale := make([]note, 8)
	for i, n := range []float64{0, 2, 4, 5, 7, 9, 11, 12} {
		scale[i] = note{262 * math.Pow(2, n/12), 1, 1, 0.35}
	}
	step("2. A scale of 8 notes, with no crackle, and the last note is not cut short.", nil, scale...)
	step("3. One note that gets quieter in steps, without clicks, then is silent for 2 seconds, then goes on.", func(p *Player) {
		for _, v := range []float64{0.7, 0.4, 0.2} {
			time.Sleep(time.Second)
			p.SetVolume(v)
		}
		time.Sleep(time.Second)
		p.Pause()
		time.Sleep(2 * time.Second)
		p.SetVolume(1)
		p.Resume()
	}, note{440, 1, 1, 6})
	step("4. 25 seconds of one note. Now plug in or unplug headphones, or pick another output in the system's\n"+
		"   sound settings, and back again. The note should move to the new output each time within about a second.",
		nil, note{392, 1, 1, 25})
	fmt.Println("\nDone. Please tell which of the 4 sounded wrong.")
}
