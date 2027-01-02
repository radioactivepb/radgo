package speex_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/speex"
)

// drain reads r to its end, or to a good number of samples, and checks what
// comes out.
func drain(t *testing.T, r *speex.Reader) {
	buf := make([]float32, 512)
	for total := 0; total < 1<<20; {
		n, err := r.ReadFloat32(buf)
		for _, v := range buf[:n] {
			if v != v || math.Abs(float64(v)) > 64 {
				t.Fatalf("a sample of %v", v)
			}
		}
		total += n
		switch {
		case err == io.EOF:
			return
		case err != nil && !errors.Is(err, audio.ErrDamaged):
			t.Fatal(err)
		case err == nil && n == 0:
			t.Fatal("no samples and no error")
		}
	}
}

// FuzzDecode reads files.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"nb.spx", "wb.spx", "uwb.spx"} {
		f.Add(load(f, name)[:1500], int64(100))
		f.Add(load(f, name), int64(-1))
	}
	f.Fuzz(func(t *testing.T, file []byte, seek int64) {
		r, err := speex.NewReader(bytes.NewReader(file), nil)
		if err != nil {
			return
		}
		drain(t, r)
		if r.SeekFrame(seek) == nil {
			drain(t, r)
		}
	})
}

// FuzzPackets gives the decoder packets of any bytes, which the checksums of
// Ogg would stop in a file.
func FuzzPackets(f *testing.F) {
	for i, name := range []string{"nb.spx", "wb.spx", "uwb.spx"} {
		p := demux(f, name)
		f.Add(p.track.CodecPrivate, p.list[0].Data, p.list[1].Data, p.list[20].Data)
		f.Add([]byte{byte(i)}, p.list[3].Data, p.list[4].Data, p.list[5].Data)
	}
	f.Fuzz(func(t *testing.T, header, a, b, c []byte) {
		p := &packets{track: media.Track{Codec: "speex", CodecPrivate: header}}
		if len(header) < 80 {
			p.track.CodecPrivate = nil
		}
		for i := range 30 {
			p.list = append(p.list, media.Packet{Data: [][]byte{a, b, c}[i%3]})
		}
		r, err := speex.NewTrackReader(p, 0, nil)
		if err != nil {
			return
		}
		drain(t, r)
	})
}
