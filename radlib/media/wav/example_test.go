package wav_test

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Save a tone as a 16-bit file and read it back.
func Example() {
	dir, err := os.MkdirTemp("", "wav")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	f, err := os.Create(filepath.Join(dir, "tone.wav"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()

	w, err := wav.NewWriter(f, audio.Format{SampleRate: 48000, Channels: 1, BitsPerSample: 16}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	tone := make([]float32, 48000)
	for i := range tone {
		tone[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	if err := w.WriteFloat32(tone); err != nil {
		fmt.Println(err)
		return
	}
	if err := w.Close(); err != nil { // fills in the sizes
		fmt.Println(err)
		return
	}

	f.Seek(0, io.SeekStart)
	r, err := wav.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(r.Format().SampleRate, "Hz,", r.Format().BitsPerSample, "bits,", r.Length(), "frames")
	if err := r.SeekFrame(47990); err != nil {
		fmt.Println(err)
		return
	}
	n, err := audio.ReadFull(r, make([]float32, 100))
	fmt.Println(n, err)
	// Output:
	// 48000 Hz, 16 bits, 48000 frames
	// 10 EOF
}
