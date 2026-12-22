package audio_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// halve is a filter: a Source that reads another Source.
type halve struct{ audio.Source }

func (h halve) ReadFloat32(dst []float32) (int, error) {
	n, err := h.Source.ReadFloat32(dst)
	for i := range dst[:n] {
		dst[i] /= 2
	}
	return n, err
}

// Filters and players take a Source, so they work with every decoder and
// with each other.
func ExampleSource() {
	var file bytes.Buffer
	w, _ := wav.NewWriter(&file, audio.Format{SampleRate: 8000, Channels: 2}, nil)
	w.WriteFloat32([]float32{0.5, -0.5, 0.25, -1})
	w.Close()

	r, err := wav.NewReader(&file, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	src := halve{r}
	buf := make([]float32, 1024*src.Format().Channels)
	for {
		n, err := src.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if errors.Is(err, audio.ErrDamaged) {
			continue // a part is lost; go on after it
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(buf[:n])
	}
	// Output:
	// [0.25 -0.25 0.125 -0.5]
}

// Times and frame positions convert through the sample rate.
func ExampleFormat() {
	f := audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}
	fmt.Println(media.ToDuration(66150, int64(f.SampleRate)))
	// Output:
	// 1.5s
}
