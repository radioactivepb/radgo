package av1

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
)

// decodeIVF gives the packets of an IVF file to a decoder, and returns the
// frames of the last and the first error.
func decodeIVF(t *testing.T, name string, push bool) (frames int, first error) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	for p := b[32:]; len(p) >= 12; {
		n := int(binary.LittleEndian.Uint32(p))
		var fs []*Frame
		if push {
			fs, err = d.Push(p[12:][:n], 0)
		} else {
			fs, err = d.Decode(p[12:][:n])
		}
		if frames = len(fs); err != nil && first == nil {
			first = err
		}
		p = p[12+n:]
	}
	return
}

// A sequence header between the tile groups of a frame must not change what
// the rest of the frame is decoded with.
func TestSequenceInsideFrame(t *testing.T) {
	for _, push := range []bool{false, true} {
		_, err := decodeIVF(t, "hostile-sequence.ivf", push)
		if err == nil || strings.Contains(err.Error(), "internal error") {
			t.Errorf("Push %v: got %v, want an error of the stream", push, err)
		}
	}
}

// A packet of 326 bytes shows a frame of 2048x1152 a hundred times.
func TestShownWithoutEnd(t *testing.T) {
	// The limit of Decode is not reached: 100 frames are 236 million pixels.
	if frames, err := decodeIVF(t, "hostile-shown.ivf", true); !errors.Is(err, ErrTooLarge) || frames > maxShownArea/(2048*1152) {
		t.Errorf("got %d frames and %v, want ErrTooLarge", frames, err)
	}
}
