package opus_test

import (
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/opus"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// Convert an Opus file to WAV with 32-bit floating-point samples, which
// need no clipping.
func Example() {
	f, err := os.Open("testdata/a.opus")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := opus.NewReader(f, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	format := r.Format()
	fmt.Println(format.SampleRate, "Hz,", format.Channels, "channels,", media.ToDuration(r.Length(), int64(format.SampleRate)))

	format.BitsPerSample, format.Float = 32, true
	w, err := wav.NewWriter(io.Discard, format, &wav.WriterOptions{Frames: r.Length()})
	if err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]float32, 4096*format.Channels)
	for {
		n, err := r.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if errors.Is(err, audio.ErrDamaged) {
			continue // the next read has sound made up for what is lost
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		if err := w.WriteFloat32(buf[:n]); err != nil {
			fmt.Println(err)
			return
		}
	}
	fmt.Println(w.Close())
	// Output:
	// 48000 Hz, 2 channels, 1.2s
	// <nil>
}

// Play the sound of a WebM file. sound.Play of sys/sound takes the Reader;
// here it is only read.
func ExampleNewTrackReader() {
	f, err := os.Open("testdata/a.webm")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	d, err := matroska.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, t := range d.Tracks() {
		if t.Codec != media.CodecOpus {
			continue
		}
		r, err := opus.NewTrackReader(d, t.ID, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		n, err := audio.ReadFull(r, make([]float32, 2*24000))
		fmt.Println(n/r.Format().Channels, "frames,", err)
		break
	}
	// Output:
	// 24000 frames, <nil>
}

// Decode packets from a network, some of which are lost.
func ExampleDecoder() {
	d, err := opus.NewDecoder(2, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	silence := []byte{0xfc, 0xff, 0xfe} // 20 ms of stereo
	buf := make([]float32, 2*opus.MaxPacketSamples)
	last := 2 * 960
	for _, packet := range [][]byte{silence, silence, nil, silence} {
		n, err := 0, error(nil)
		if packet != nil {
			n, err = d.Decode(buf, packet)
		}
		if packet == nil || err != nil {
			n = last // as much as the packet before had
			d.Conceal(buf[:n])
		}
		last = n
		fmt.Println(n/2, "frames")
	}
	// Output:
	// 960 frames
	// 960 frames
	// 960 frames
	// 960 frames
}
