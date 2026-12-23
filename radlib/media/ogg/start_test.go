package ogg

import (
	"bytes"
	"io"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// shift returns f with cut taken from the granule positions of its data
// pages, as if it began that much later.
func shift(t *testing.T, f []byte, cut int64) []byte {
	t.Helper()
	var out bytes.Buffer
	pr, pw := NewPageReader(bytes.NewReader(f)), NewPageWriter(&out)
	for i := 0; ; i++ {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			return out.Bytes()
		}
		if err != nil {
			t.Fatal(err)
		}
		if i > 1 && pg.Granule != -1 { // behind OpusHead and OpusTags
			pg.Granule -= cut
		}
		if err := pw.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
}

func first(t *testing.T, r *Reader) media.Packet {
	t.Helper()
	p, err := r.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestBeforeStart reads files with whole pages from before their start
// (#141): the times go on evenly, and Seek reaches every packet by its time.
func TestBeforeStart(t *testing.T) {
	const n, size = 300, 960
	f := opusFile(t, n, 0)
	for _, cut := range []int64{0, 100, 5 * size, 5*size + 7, 6*size - 1, 40000, n*size - 500, n * size, n*size + 5000} {
		r, err := NewReader(bytes.NewReader(shift(t, f, cut)))
		if err != nil {
			t.Fatal(err)
		}
		all := drain(t, r)
		if len(all) != n {
			t.Fatalf("cut %d: %d packets", cut, len(all))
		}
		for i, p := range all {
			if want := int64(i)*size - cut; p.PTS != want {
				t.Fatalf("cut %d: packet %d at %d, want %d", cut, i, p.PTS, want)
			}
		}
		// Seek takes presentation times, without the pre-skip of 312.
		preroll := time.Duration(r.Tracks()[0].SeekPreroll)
		for i, p := range all {
			at := media.ToDuration(p.PTS-312, 48000)
			if err := r.Seek(1, at+preroll); err != nil {
				t.Fatal(err)
			}
			got := first(t, r)
			if got.PTS > p.PTS || got.PTS < p.PTS-10*size {
				t.Fatalf("cut %d: Seek to packet %d at %d goes to %d", cut, i, p.PTS, got.PTS)
			}
			if j := int64(got.Data[1]) | int64(got.Data[2])<<8; j*size-cut != got.PTS {
				t.Fatalf("cut %d: after Seek to %d packet %d has time %d", cut, i, j, got.PTS)
			}
		}
		for _, at := range []time.Duration{-1 << 63, -time.Hour} {
			if err := r.Seek(1, at); err != nil {
				t.Fatal(err)
			}
			if got := first(t, r); got.PTS != -cut {
				t.Errorf("cut %d: Seek(%v) goes to %d", cut, at, got.PTS)
			}
		}
	}
}

// TestOnePage: when the only page ends early, the end is cut off, not the
// start.
func TestOnePage(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312}); err != nil {
		t.Fatal(err)
	}
	for i := range int64(4) {
		dur := int64(960)
		if i == 3 {
			dur = 100
		}
		if err := w.WritePacket(media.Packet{Track: 1, PTS: i * 960, Duration: dur, Data: []byte{0xf8, 1, 2}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	all := drain(t, r)
	for i, p := range all {
		if p.PTS != int64(i)*960 || i == 3 && p.Duration != 100 {
			t.Errorf("packet %d at %d for %d", i, p.PTS, p.Duration)
		}
	}
	if len(all) != 4 {
		t.Errorf("%d packets", len(all))
	}
}

// TestTheoraSeekTimes: a frame has the same time after a Seek as before.
func TestTheoraSeekTimes(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	id, err := w.AddTrack(theoraTrack())
	if err != nil {
		t.Fatal(err)
	}
	w.PageDuration = 0.1
	for i := range int64(500) {
		b := make([]byte, 100)
		if i%16 != 0 {
			b[0] = 0x40
		}
		b[1], b[2] = byte(i), byte(i>>8)
		if err := w.WritePacket(media.Packet{Track: id, PTS: i, Key: i%16 == 0, Data: b}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	all := drain(t, r)
	for i, p := range all {
		if err := r.Seek(id, media.ToDuration(p.PTS, r.Tracks()[0].Timescale)); err != nil {
			t.Fatal(err)
		}
		got := first(t, r)
		if j := int(got.Data[1]) | int(got.Data[2])<<8; got.PTS != all[j].PTS {
			t.Fatalf("frame %d: at %d after Seek to frame %d, before at %d", j, got.PTS, i, all[j].PTS)
		}
	}
}

// TestSeekStartTwoTracks: a Seek to the start of one track gives the packets
// of both, without their headers, also in a later group of a chained file.
func TestSeekStartTwoTracks(t *testing.T) {
	var f []byte
	for tag := range byte(2) {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.PageDuration = 0.1
		for range 2 {
			if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312}); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 100 {
			if err := w.WritePacket(media.Packet{Track: 1 + i%2, PTS: int64(i/2) * 960, Data: []byte{0xf8, byte(i), tag}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		f = append(f, buf.Bytes()...)
	}
	r, err := NewReader(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	all := drain(t, r)
	if len(all) != 200 || len(r.Tracks()) != 4 {
		t.Fatalf("%d packets, %d tracks", len(all), len(r.Tracks()))
	}
	for id := 1; id <= 4; id++ {
		want := all[(id-1)/2*100:]
		for _, at := range []time.Duration{0, -time.Second, 100 * time.Millisecond} {
			if err := r.Seek(id, at); err != nil {
				t.Fatal(err)
			}
			got := drain(t, r)
			if len(got) != len(want) {
				t.Errorf("Seek(%d, %v): %d packets, want %d", id, at, len(got), len(want))
				continue
			}
			for i, p := range got {
				if p.PTS != want[i].PTS || p.Track != want[i].Track || !bytes.Equal(p.Data, want[i].Data) {
					t.Fatalf("Seek(%d, %v): packet %d is %v, want %v", id, at, i, p, want[i])
				}
			}
		}
	}
	if len(r.Tracks()) != 4 {
		t.Errorf("%d tracks", len(r.Tracks()))
	}
}
