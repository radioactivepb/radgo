package audio

import (
	"errors"
	"io"
	"testing"
)

// steps is a Source that gives its reads one after the other.
type steps struct {
	ch    int
	reads []step
}

type step struct {
	n   int
	err error
}

func (s *steps) Format() Format { return Format{SampleRate: 8000, Channels: s.ch} }

func (s *steps) ReadFloat32(dst []float32) (int, error) {
	if len(dst) < s.ch {
		return 0, io.ErrShortBuffer
	}
	if len(s.reads) == 0 {
		return 0, io.EOF
	}
	r := s.reads[0]
	s.reads = s.reads[1:]
	return min(r.n, len(dst)/s.ch*s.ch), r.err
}

func TestReadFull(t *testing.T) {
	for _, c := range []struct {
		name  string
		size  int
		reads []step
		n     int
		err   error
	}{
		{"several reads", 6, []step{{2, nil}, {2, nil}, {2, nil}}, 6, nil},
		{"end", 6, []step{{4, nil}}, 4, io.EOF},
		{"damage", 6, []step{{2, nil}, {0, ErrDamaged}}, 2, ErrDamaged},
		{"not whole frames", 5, []step{{4, nil}}, 4, io.ErrShortBuffer},
		{"no progress", 4, []step{{2, nil}, {0, nil}}, 2, io.ErrNoProgress},
		{"empty", 0, nil, 0, nil},
	} {
		n, err := ReadFull(&steps{2, c.reads}, make([]float32, c.size))
		if n != c.n || !errors.Is(err, c.err) {
			t.Errorf("%s: %d, %v; want %d, %v", c.name, n, err, c.n, c.err)
		}
	}
}

func TestLayouts(t *testing.T) {
	for ch := 1; ch <= 8; ch++ {
		if got := DefaultLayout(ch).Channels(); got != ch {
			t.Errorf("DefaultLayout(%d) has %d channels", ch, got)
		}
	}
	if DefaultLayout(0) != 0 || DefaultLayout(9) != 0 || DefaultLayout(-1) != 0 {
		t.Error("DefaultLayout of an odd count is not 0")
	}
	// The values of the WAVE channel mask.
	if Surround51 != 0x3f || Surround71 != 0x63f || Quad != 0x33 || Mono != 4 || TopBackRight != 0x20000 {
		t.Errorf("mask values: %#x %#x %#x %#x %#x", Surround51, Surround71, Quad, Mono, TopBackRight)
	}
	for _, c := range []struct {
		mask uint32
		ch   int
		want Layout
	}{
		{0x3f, 6, Surround51},
		{0x3f, 2, Stereo},
		{0x3, 6, 0},
		{0, 2, 0},
		{0x80000001, 1, FrontLeft},
		{0x3f, 0, 0},
	} {
		if got := LayoutFromMask(c.mask, c.ch); got != c.want {
			t.Errorf("LayoutFromMask(%#x, %d) = %#x, want %#x", c.mask, c.ch, got, c.want)
		}
	}
}
