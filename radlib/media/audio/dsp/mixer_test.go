package dsp

import (
	"errors"
	"io"
	"math"
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

func mono(rate int) audio.Format { return audio.Format{SampleRate: rate, Channels: 1} }

func TestMixerSum(t *testing.T) {
	a, b, c := noise(1, 5000, 1), noise(2, 3000, 1), noise(3, 7001, 1)
	want := make([]float32, 7001)
	copy(want, a)
	for i, v := range b {
		want[i] += v
	}
	g := float32(math.Pow(10, -0.5))
	for i, v := range c {
		// The conversion keeps the compiler from fusing the two steps into
		// one with another rounding, as it does on arm64.
		want[i] += float32(v * g)
	}
	for _, size := range []int{1, 333, 9000} {
		m := must(NewMixer(mono(8000)))
		var in [3]*Input
		for i, s := range [][]float32{a, b, c} {
			src := newClip(8000, 1, s)
			src.max = 100 + 57*i
			in[i] = must(m.Add(src, &InputOptions{[]float64{0, 0, -10}[i]}))
		}
		m.Finish()
		if _, err := m.Add(newClip(8000, 1, a), nil); err != ErrFinished {
			t.Errorf("Add after Finish: %v", err)
		}
		got, _ := drain(t, m, size, nil)
		if !slices.Equal(got, want) {
			t.Errorf("reads of %d: wrong sum", size)
		}
		for _, p := range in {
			<-p.Done()
			if p.Err() != io.EOF {
				t.Errorf("input ended with %v", p.Err())
			}
		}
	}
}

func TestMixerWithoutInputs(t *testing.T) {
	m := must(NewMixer(mono(8000)))
	buf := make([]float32, 100)
	for range 3 {
		buf[7] = 1
		if n, err := m.ReadFloat32(buf); n != 100 || err != nil || slices.Max(buf) != 0 {
			t.Fatalf("empty mixer: %d, %v", n, err)
		}
	}
	// An input that comes later plays from its start, then it is silent
	// again.
	in := must(m.Add(newClip(8000, 1, []float32{0.5, 0.25}), nil))
	if in.Err() != nil {
		t.Error(in.Err())
	}
	m.ReadFloat32(buf)
	if buf[0] != 0.5 || buf[1] != 0.25 || buf[2] != 0 {
		t.Errorf("late input: %v", buf[:3])
	}
	if n, err := m.ReadFloat32(buf); n != 100 || err != nil || buf[0] != 0 {
		t.Errorf("after the input: %d, %v, %v", n, err, buf[0])
	}
	if in.Err() != io.EOF {
		t.Error(in.Err())
	}
	m.Finish()
	if n, err := m.ReadFloat32(buf); n != 0 || err != io.EOF {
		t.Errorf("finished: %d, %v", n, err)
	}
}

func TestMixerRemove(t *testing.T) {
	m := must(NewMixer(mono(1000))) // a fade is 20 frames
	ones := slices.Repeat([]float32{1}, 100000)
	in := must(m.Add(newClip(1000, 1, ones), nil))
	other := must(m.Add(newClip(1000, 1, ones), &InputOptions{math.Inf(-1)}))
	never := must(m.Add(newClip(1000, 1, ones), nil))
	never.Remove()
	buf := make([]float32, 50)
	m.ReadFloat32(buf)
	if buf[0] != 1 || never.Err() != ErrRemoved {
		t.Errorf("removed before the first read: %v, %v", buf[0], never.Err())
	}
	in.Remove()
	in.Remove()
	in.SetGain(20) // too late
	other.Remove()
	if in.Err() != nil {
		t.Error("gone before a read")
	}
	if other.Err() != ErrRemoved {
		t.Error("an input that is not heard waits for a read")
	}
	in.SetGain(0)
	var got []float32
	for range 10 {
		n, err := m.ReadFloat32(buf[:7])
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, buf[:n]...)
	}
	for i, v := range got {
		if want := max(0, 1-float32(i)/20); math.Abs(float64(v-want)) > 1e-6 {
			t.Fatalf("fade at %d is %v, want %v", i, v, want)
		}
	}
	<-in.Done()
	<-other.Done()
	if in.Err() != ErrRemoved || other.Err() != ErrRemoved || len(m.inputs) != 0 {
		t.Errorf("%v, %v, %d inputs", in.Err(), other.Err(), len(m.inputs))
	}
}

// ended says whether the input is out.
func ended(p *Input) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

// Without reads an input leaves at once unless it is heard.
func TestMixerRemoveIdle(t *testing.T) {
	m := must(NewMixer(mono(1000)))
	ones := slices.Repeat([]float32{1}, 100000)
	add := func() *Input { return must(m.Add(newClip(1000, 1, ones), nil)) }
	in, heard := add(), add()
	in.Remove()
	if !ended(in) || in.Err() != ErrRemoved || len(m.inputs) != 1 {
		t.Errorf("not started: %v, %d inputs", in.Err(), len(m.inputs))
	}
	in.Remove() // must not close Done again

	buf := make([]float32, 50)
	m.ReadFloat32(buf)
	heard.SetGain(math.Inf(-1)) // not yet in the mix
	heard.Remove()
	if ended(heard) {
		t.Error("gone without a fade")
	}
	// It is out after the read with the end of the fade, not one later.
	m.ReadFloat32(buf[:19])
	if ended(heard) {
		t.Error("gone before the end of the fade")
	}
	m.ReadFloat32(buf[:1])
	if !ended(heard) {
		t.Error("not gone after the fade")
	}

	// A Reset ends a fade, and nothing is heard after it.
	fading, playing := add(), add()
	m.ReadFloat32(buf[:10])
	fading.Remove()
	m.ReadFloat32(buf[:10])
	if ended(fading) {
		t.Error("gone within the fade")
	}
	m.Reset()
	if !ended(fading) || ended(playing) {
		t.Errorf("after Reset: %v, %v", fading.Err(), playing.Err())
	}
	playing.Remove()
	if !ended(playing) {
		t.Error("still there after Reset and Remove")
	}
}

// gate is a source whose read waits.
type gate struct {
	*clip
	in, out chan struct{}
}

func (g *gate) ReadFloat32(dst []float32) (int, error) {
	g.in <- struct{}{}
	<-g.out
	return g.clip.ReadFloat32(dst)
}

// Remove during the last read before a pause is not forgotten, and Close
// waits for the read.
func TestMixerDuringRead(t *testing.T) {
	m := must(NewMixer(mono(1000)))
	g := &gate{newClip(1000, 1, make([]float32, 1000)), make(chan struct{}), make(chan struct{})}
	slow := must(m.Add(g, nil))
	quiet := must(m.Add(newClip(1000, 1, make([]float32, 1000)), &InputOptions{math.Inf(-1)}))
	read := make(chan error)
	go func() {
		_, err := m.ReadFloat32(make([]float32, 10))
		read <- err
	}()
	<-g.in
	late := must(m.Add(newClip(1000, 1, make([]float32, 1000)), nil))
	quiet.Remove()
	late.Remove()
	if ended(quiet) || ended(late) {
		t.Error("gone while the mixer reads")
	}
	g.out <- struct{}{}
	if err := <-read; err != nil || !ended(quiet) || !ended(late) || ended(slow) {
		t.Errorf("after the read: %v, %v, %v, %v", err, quiet.Err(), late.Err(), slow.Err())
	}

	go func() {
		_, err := m.ReadFloat32(make([]float32, 10))
		read <- err
	}()
	<-g.in
	closed := make(chan struct{})
	for range 2 {
		go func() {
			m.Close()
			if !ended(slow) {
				t.Error("Close returned before the input was out")
			}
			closed <- struct{}{}
		}()
	}
	for { // until a Close has begun
		if _, err := m.Add(newClip(1000, 1, nil), nil); err == ErrClosed {
			break
		}
	}
	select {
	case <-closed:
		t.Error("Close did not wait for the read")
	default:
	}
	if ended(slow) {
		t.Error("an input is out while it is read")
	}
	g.out <- struct{}{}
	if err := <-read; err != nil {
		t.Error(err)
	}
	<-closed
	<-closed
}

func TestMixerClose(t *testing.T) {
	m := must(NewMixer(mono(1000)))
	ones := slices.Repeat([]float32{1}, 1000)
	over := must(m.Add(newClip(1000, 1, nil), nil))
	in, waiting := must(m.Add(newClip(1000, 1, ones), nil)), (*Input)(nil)
	buf := make([]float32, 50)
	m.ReadFloat32(buf)
	in.Remove()
	waiting = must(m.Add(newClip(1000, 1, ones), nil))
	for range 2 {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	}
	if !ended(in) || !ended(waiting) || in.Err() != ErrClosed || waiting.Err() != ErrClosed || over.Err() != io.EOF {
		t.Errorf("inputs: %v, %v, %v", in.Err(), waiting.Err(), over.Err())
	}
	in.Remove()
	m.Finish()
	m.Reset()
	if n, err := m.ReadFloat32(buf); n != 0 || err != ErrClosed {
		t.Errorf("read: %d, %v", n, err)
	}
	if _, err := m.Add(newClip(1000, 1, ones), nil); err != ErrClosed {
		t.Errorf("Add: %v", err)
	}
	m = must(NewMixer(mono(1000)))
	m.Finish()
	m.ReadFloat32(buf)
	m.Close()
	if _, err := m.ReadFloat32(buf); err != ErrClosed {
		t.Errorf("read after the end and Close: %v", err)
	}
}

func TestMixerZero(t *testing.T) {
	var m Mixer
	if _, err := m.Add(newClip(8000, 1, nil), nil); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
	if _, err := m.Add(&clip{}, nil); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
	if n, err := m.ReadFloat32(make([]float32, 10)); n != 0 || err != ErrFormat {
		t.Error(n, err)
	}
	m.Reset()
	m.Finish()
	m.Close()
}

// Inputs are added and removed, and the mixer is closed, from many
// goroutines during reads: every Done closes, and no source is used after
// it.
func TestMixerRace(t *testing.T) {
	for range 20 {
		m := must(NewMixer(mono(1000)))
		var all sync.WaitGroup
		spawn := func(f func()) {
			all.Add(1)
			go func() {
				defer all.Done()
				f()
			}()
		}
		for k := range 4 {
			spawn(func() {
				for i := 0; ; i++ {
					src := newClip(1000, 1, make([]float32, 100+i%50))
					in, err := m.Add(src, &InputOptions{[]float64{0, math.Inf(-1)}[i%2]})
					if err == ErrClosed {
						return
					}
					if i%3 == 0 {
						in.SetGain(-3)
					}
					if (i+k)%5 != 0 {
						in.Remove()
					}
					<-in.Done()
					src.pos = 0 // a race if the mixer still reads
				}
			})
		}
		buf := make([]float32, 16)
		spawn(func() {
			for i := 0; ; i++ {
				if _, err := m.ReadFloat32(buf); err == ErrClosed {
					return
				} else if err != nil {
					t.Error(err)
				}
				if i%50 == 0 {
					m.Reset()
				}
				if i == 300 {
					spawn(func() { m.Close() })
				}
			}
		})
		all.Wait()
	}
}

// One input that fails or is damaged does not stop the others.
func TestMixerErrors(t *testing.T) {
	broken := errors.New("broken")
	a := newClip(8000, 1, noise(1, 3000, 0.1))
	a.end = broken
	b := newClip(8000, 1, noise(2, 5000, 0.1))
	b.bad = map[int]int{100: 1, 4000: 2}
	m := must(NewMixer(mono(8000)))
	pa, pb := must(m.Add(a, nil)), must(m.Add(b, nil))
	m.Finish()
	got, events := drain(t, m, 256, nil)
	want := slices.Clone(b.s)
	for i, v := range a.s {
		want[i] = v + want[i]
	}
	if !slices.Equal(got, want) {
		t.Error("wrong sum")
	}
	if !slices.Equal(events, []event{{100, damageAt(100)}, {4000, damageAt(4000)}, {4000, damageAt(4000)}, {5000, io.EOF}}) {
		t.Errorf("events %v", events)
	}
	if pa.Err() != broken || pb.Err() != io.EOF {
		t.Errorf("inputs ended with %v and %v", pa.Err(), pb.Err())
	}
}

func TestMixerFormats(t *testing.T) {
	m := must(NewMixer(audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}))
	for _, c := range []struct {
		f    audio.Format
		want error
	}{
		{audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo, BitsPerSample: 8}, nil},
		{audio.Format{SampleRate: 48000, Channels: 2}, nil},
		{audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, ErrFormat},
		{audio.Format{SampleRate: 48000, Channels: 1, Layout: audio.Mono}, ErrFormat},
		{audio.Format{SampleRate: 48000, Channels: 2, Layout: sides}, ErrFormat},
	} {
		if _, err := m.Add(&clip{f: c.f}, nil); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.f, err)
		}
	}
}

func BenchmarkMixer(b *testing.B) {
	bench(b, func(s audio.Source) (audio.Source, error) {
		m, err := NewMixer(s.Format())
		for i := range 8 {
			m.Add(&loop{newClip(48000, 2, noise(uint64(i), 9600, 0.1))}, &InputOptions{-3})
		}
		return m, err
	})
}
