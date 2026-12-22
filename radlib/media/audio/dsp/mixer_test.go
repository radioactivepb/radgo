package dsp

import (
	"errors"
	"io"
	"math"
	"slices"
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
		want[i] += v * g
	}
	for _, size := range []int{1, 333, 9000} {
		m := must(NewMixer(mono(8000)))
		var in [3]*Input
		for i, s := range [][]float32{a, b, c} {
			src := newClip(8000, 1, s)
			src.max = 100 + 57*i
			in[i] = must(m.Add(src, []float64{0, 0, -10}[i]))
		}
		m.Finish()
		if _, err := m.Add(newClip(8000, 1, a), 0); err != ErrFinished {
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
	in := must(m.Add(newClip(8000, 1, []float32{0.5, 0.25}), 0))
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
	in := must(m.Add(newClip(1000, 1, ones), 0))
	other := must(m.Add(newClip(1000, 1, ones), math.Inf(-1)))
	never := must(m.Add(newClip(1000, 1, ones), 0))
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

// One input that fails or is damaged does not stop the others.
func TestMixerErrors(t *testing.T) {
	broken := errors.New("broken")
	a := newClip(8000, 1, noise(1, 3000, 0.1))
	a.end = broken
	b := newClip(8000, 1, noise(2, 5000, 0.1))
	b.bad = map[int]int{100: 1, 4000: 2}
	m := must(NewMixer(mono(8000)))
	pa, pb := must(m.Add(a, 0)), must(m.Add(b, 0))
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
		if _, err := m.Add(&clip{f: c.f}, 0); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.f, err)
		}
	}
}

func BenchmarkMixer(b *testing.B) {
	bench(b, func(s audio.Source) (audio.Source, error) {
		m, err := NewMixer(s.Format())
		for i := range 8 {
			m.Add(&loop{newClip(48000, 2, noise(uint64(i), 9600, 0.1))}, -3)
		}
		return m, err
	})
}
