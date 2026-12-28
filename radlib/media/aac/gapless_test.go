package aac

import (
	"bytes"
	"math"
	"testing"
)

// TestGapless plays files that state the encoder's delay and padding in the
// way of iTunes: they give as many frames as went into the encoder, each at
// its place.
func TestGapless(t *testing.T) {
	const frames = 17640
	in := make([]float64, frames) // the left channel, see gen.sh
	for i := range in {
		s := float64(i) / 44100
		in[i] = .4 * math.Sin(2*math.Pi*(300+2000*s)*s)
	}
	for _, name := range []string{"gapless.m4a", "gapless-he.m4a"} {
		t.Run(name, func(t *testing.T) {
			he := name == "gapless-he.m4a"
			if he && !highEfficiency {
				t.Skip("built without HE-AAC")
			}
			b := testFile(t, name)
			r := open(t, b)
			got := readAll(t, r)
			if n := int64(len(got) / 2); n != r.Length() || n < frames || n > frames+1 { // HE-AAC counts by two
				t.Errorf("%d frames, length %d, want %d", n, r.Length(), frames)
			}
			best, late := 0., 0
			for d := -1500; d <= 1500; d++ {
				var sum float64
				for i := 1500; i < frames-1500; i++ {
					sum += in[i] * float64(got[2*(i+d)])
				}
				if sum > best {
					best, late = sum, d
				}
			}
			if late < -1 || late > 1 || !he && late != 0 {
				t.Errorf("the sound is %d frames late", late)
			}

			// Numbers that don't add up to the file are not believed.
			at := bytes.Index(b, []byte(" 00000000 00000800 "))
			if at < 0 {
				t.Fatal("no numbers of iTunes")
			}
			b = bytes.Clone(b)
			b[at+17] = '1'
			if n := open(t, b).Length(); n <= frames+1 || n%1024 != 0 {
				t.Errorf("with wrong numbers: %d frames", n)
			}
		})
	}
}
