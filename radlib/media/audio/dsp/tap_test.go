package dsp

import (
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// numbers are frames that say where they are: n, then -n.
func numbers(n int) []float32 {
	s := make([]float32, 2*n)
	for i := range n {
		s[2*i], s[2*i+1] = float32(i+1), float32(-i-1)
	}
	return s
}

// Whatever was read, Window gives the frames before the position asked for,
// and silence where it has none.
func TestTapWindow(t *testing.T) {
	const n, keep = 5000, 800
	all := numbers(n)
	src := newClip(8000, 2, all)
	tap := must(NewTap(src, &TapOptions{History: 100 * time.Millisecond}))
	rng := rand.New(rand.NewPCG(3, 4))
	read := 0
	for {
		buf := make([]float32, 2*(1+rng.IntN(1200))) // some more than the history
		k, err := tap.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if !slices.Equal(buf[:k], all[2*read:2*read+k]) {
			t.Fatalf("frame %d: the samples changed", read)
		}
		read += k / 2
		if got := tap.Frames(); got != int64(read) {
			t.Fatalf("Frames %d, read %d", got, read)
		}
		for range 20 {
			size := rng.IntN(1000)
			end := rng.IntN(read+600) - 300
			dst := make([]float32, 2*size)
			for i := range dst {
				dst[i] = 9
			}
			had := tap.Window(dst, int64(end))
			want, have := make([]float32, 2*size), 0
			for i := range size {
				if f := end - size + i; f >= 0 && f >= read-keep && f < read {
					want[2*i], want[2*i+1] = all[2*f], all[2*f+1]
					have++
				}
			}
			if had != have || !slices.Equal(dst, want) {
				t.Fatalf("read %d, window of %d before %d: had %d, want %d", read, size, end, had, have)
			}
		}
	}
	odd := []float32{9, 9, 9}
	if tap.Window(odd, n) != 1 || odd[2] != 0 {
		t.Errorf("half a frame: %v", odd)
	}
	src.pos = 0
	tap.Reset()
	if tap.Frames() != 0 || tap.Window(odd, n) != 0 {
		t.Error("Reset keeps frames")
	}
}

// Window may run beside the reads.
func TestTapConcurrent(t *testing.T) {
	tap := must(NewTap(&loop{newClip(48000, 2, noise(1, 4096, 0.5))}, nil))
	done := make(chan struct{})
	go func() {
		defer close(done)
		dst := make([]float32, 8192)
		for range 200 {
			tap.Window(dst, tap.Frames())
		}
	}()
	buf := make([]float32, 512)
	for {
		select {
		case <-done:
			return
		default:
			if _, err := tap.ReadFloat32(buf); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func BenchmarkTap(b *testing.B) {
	bench(b, func(s audio.Source) (audio.Source, error) { return NewTap(s, nil) })
}
