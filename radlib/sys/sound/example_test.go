package sound_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/sys/sound"
)

// Play a FLAC file from 0:30 to its end.
func Example() {
	f, err := os.Open("song.flac")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	dec, err := flac.NewReader(f, nil)
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	p, err := sound.Play(ctx, dec, &sound.PlayOptions{Options: sound.Options{Name: "Example Player"}})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	p.SetVolume(0.5)
	if err := p.SeekFrame(30 * int64(dec.Format().SampleRate)); err != nil {
		log.Fatal(err)
	}
	if err := p.Wait(ctx); err != nil {
		log.Fatal(err)
	}
}

// A podcast player: the decoder, then the speed without a change of
// pitch, then a limiter. To seek, Do moves the decoder while nothing
// reads, and resets the filters with one call to the last.
func ExamplePlayer_Do() {
	f, err := os.Open("podcast.flac")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	dec, err := flac.NewReader(f, nil)
	if err != nil {
		log.Fatal(err)
	}
	tempo, err := dsp.NewTempo(dec, &dsp.TempoOptions{Speed: 1.5})
	if err != nil {
		log.Fatal(err)
	}
	last, err := dsp.NewGain(tempo, nil)
	if err != nil {
		log.Fatal(err)
	}
	p, err := sound.Play(context.Background(), last, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()

	err = p.Do(func() error {
		if err := dec.SeekFrame(60 * int64(dec.Format().SampleRate)); err != nil { // to 1:00
			return err
		}
		last.Reset()
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	p.Wait(context.Background())
}

// Show how far a Player is, twice a second. Position counts frames of
// what is heard, not of what was read ahead.
func ExamplePlayer_Position() {
	var p *sound.Player // from sound.Play
	const rate = 44100  // the source's Format().SampleRate

	for range time.Tick(500 * time.Millisecond) {
		fmt.Println(media.ToDuration(p.Position(), rate).Truncate(time.Second))
	}
}

// A program that computes its samples writes them to a Stream: here a
// tone of one second that fades out.
func ExampleOpen() {
	ctx := context.Background()
	const rate = 48000
	s, err := sound.Open(ctx, audio.Format{SampleRate: rate, Channels: 1}, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	buf := make([]float32, rate)
	for i := range buf {
		t := float64(i) / rate
		buf[i] = float32(0.2 * (1 - t) * math.Sin(2*math.Pi*440*t))
	}
	if _, err := s.Write(buf); err != nil {
		log.Fatal(err)
	}
	if err := s.Drain(ctx); err != nil { // hear it to its end
		log.Fatal(err)
	}
}

// List the devices for a menu. A computer without sound is not an error
// for most programs.
func ExampleDevices() {
	devices, err := sound.Devices(context.Background())
	if errors.Is(err, sound.ErrNoDevice) || err == nil && len(devices) == 0 {
		fmt.Println("no sound here")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range devices {
		fmt.Println(d.Name, d.ID) // the ID goes in Options.Device
	}
}

// A source of the program's own: 100 ms of a click track.
type clicks struct{ at int }

func (c *clicks) Format() audio.Format { return audio.Format{SampleRate: 8000, Channels: 1} }

func (c *clicks) ReadFloat32(p []float32) (int, error) {
	if c.at == 800 {
		return 0, io.EOF
	}
	n := min(len(p), 800-c.at)
	for i := range p[:n] {
		p[i] = 0
		if (c.at+i)%400 == 0 {
			p[i] = 0.5
		}
	}
	c.at += n
	return n, nil
}

// Any audio.Source can be played, not only a decoder.
func ExamplePlay() {
	p, err := sound.Play(context.Background(), &clicks{}, &sound.PlayOptions{
		OnEnd: func(err error) { log.Println("played", err) },
	})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	p.Wait(context.Background())
}

// Take the sound of one program, here the process given on the command line,
// and show how loud it is.
func ExampleCaptureProgram() {
	pid, err := strconv.Atoi(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	c, err := sound.CaptureProgram(ctx, pid, &sound.CaptureOptions{Name: "Example"})
	if errors.Is(err, errors.ErrUnsupported) {
		fmt.Println("not on this system")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close() // the program gets its speakers back

	buf := make([]float32, c.Format().SampleRate/10*c.Format().Channels)
	for {
		n, err := c.ReadFloat32(buf)
		var peak float32
		for _, v := range buf[:n] {
			peak = max(peak, v, -v)
		}
		fmt.Printf("\r%.2f", peak)
		if err != nil {
			log.Fatal(err)
		}
	}
}
