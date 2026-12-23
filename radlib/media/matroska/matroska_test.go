package matroska

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

func readAll(t *testing.T, r *Reader) []media.Packet {
	t.Helper()
	var ps []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return ps
		}
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
}

func openSmall(t *testing.T) (*Reader, []byte) {
	b, err := os.ReadFile("testdata/small.webm")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r, b
}

func TestSmall(t *testing.T) {
	r, _ := openSmall(t)
	if r.DocType != "webm" {
		t.Errorf("doctype %q", r.DocType)
	}
	tr := r.Tracks()
	if len(tr) != 2 || tr[0].Codec != media.CodecVP9 || tr[0].Width != 64 || tr[0].Height != 48 ||
		tr[1].Codec != media.CodecOpus || tr[1].CodecDelay != 312 || tr[1].SampleRate != 48000 || tr[1].SeekPreroll != 80000000 {
		t.Fatalf("tracks %+v", tr)
	}
	if d := media.ToDuration(tr[0].Duration, tr[0].Timescale); d < 3*time.Second || d > 3100*time.Millisecond {
		t.Errorf("duration %v", d)
	}
	ps := readAll(t, r)
	n := map[int]int{}
	keys := 0
	for _, p := range ps {
		n[p.Track]++
		if p.Track == 1 && p.Key {
			keys++
		}
	}
	if n[1] != 30 || n[2] != 151 || keys != 3 {
		t.Errorf("packets %v keys %d", n, keys)
	}
}

func TestRoundTrip(t *testing.T) {
	r, _ := openSmall(t)
	in := readAll(t, r)
	for _, live := range []bool{false, true} {
		var buf bytes.Buffer
		ws := &memWS{}
		var w *Writer
		if live {
			w = NewWriter(&buf)
		} else {
			w = NewWriter(ws)
		}
		for _, tr := range r.Tracks() {
			if _, err := w.AddTrack(tr); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range in {
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		if !live {
			data = ws.b
		}
		r2, err := NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(live, err)
		}
		for i, tr := range r2.Tracks() {
			o := r.Tracks()[i]
			if tr.Codec != o.Codec || !bytes.Equal(tr.CodecPrivate, o.CodecPrivate) || tr.CodecDelay != o.CodecDelay ||
				tr.Width != o.Width || tr.SampleRate != o.SampleRate || tr.Channels != o.Channels {
				t.Errorf("live=%v: track %d changed: %+v", live, i, tr)
			}
		}
		if !live && r2.Tracks()[0].Duration == 0 {
			t.Errorf("no duration")
		}
		out := readAll(t, r2)
		if len(out) != len(in) {
			t.Fatalf("live=%v: %d packets, want %d", live, len(out), len(in))
		}
		for i := range in {
			if out[i].PTS != in[i].PTS || out[i].Key != in[i].Key || !bytes.Equal(out[i].Data, in[i].Data) {
				t.Fatalf("live=%v: packet %d: %+v want %+v", live, i, out[i].PTS, in[i].PTS)
			}
		}
		if !live {
			if len(r2.cues) == 0 && !r2.cuesRead && r2.cuesPos < 0 {
				t.Errorf("no cues")
			}
		}
	}
}

// memWS is an in-memory io.WriteSeeker.
type memWS struct {
	b   []byte
	pos int64
}

func (m *memWS) Write(p []byte) (int, error) {
	if need := int(m.pos) + len(p); need > len(m.b) {
		m.b = append(m.b, make([]byte, need-len(m.b))...)
	}
	copy(m.b[m.pos:], p)
	m.pos += int64(len(p))
	return len(p), nil
}

func (m *memWS) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += m.pos
	case io.SeekEnd:
		off += int64(len(m.b))
	}
	m.pos = off
	return off, nil
}

func TestSeek(t *testing.T) {
	// A 60 s file with a key frame every second.
	ws := &memWS{}
	w := NewWriter(ws)
	w.AddTrack(media.Track{Codec: media.CodecVP8, Width: 16, Height: 16, FrameRate: 25})
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1})
	ai := 0
	for i := 0; i < 1500; i++ {
		ms := int64(i) * 40
		for ; int64(ai)*20 <= ms; ai++ {
			w.WritePacket(media.Packet{Track: 2, PTS: int64(ai) * 20, Data: []byte{0xf8, byte(ai), byte(ai >> 8)}})
		}
		w.WritePacket(media.Packet{Track: 1, PTS: ms, Key: i%25 == 0, Data: []byte{byte(i), byte(i >> 8), 0}})
	}
	w.Close()
	for _, withCues := range []bool{true, false} {
		r, err := NewReader(bytes.NewReader(ws.b))
		if err != nil {
			t.Fatal(err)
		}
		if !withCues {
			r.cuesPos = -1
			r.cuesRead = true
			r.cues = nil
		}
		for _, target := range []time.Duration{0, 999 * time.Millisecond, 17*time.Second + 500*time.Millisecond, 59 * time.Second, 90 * time.Second} {
			if err := r.Seek(1, target); err != nil {
				t.Fatal(err)
			}
			var p media.Packet
			for {
				p, err = r.ReadPacket()
				if err != nil {
					t.Fatalf("cues=%v seek %v: %v", withCues, target, err)
				}
				if p.Track == 1 {
					break
				}
			}
			goal := min(target, 59*time.Second+960*time.Millisecond)
			got := media.ToDuration(p.PTS, 1000)
			if !p.Key || got > goal || goal-got >= time.Second {
				t.Errorf("cues=%v seek %v: first video packet at %v key=%v", withCues, target, got, p.Key)
			}
		}
	}
}

func TestLacing(t *testing.T) {
	frames := [][]byte{[]byte("a"), make([]byte, 300), []byte("bcd"), {}}
	// Xiph
	x := []byte{3}
	for _, f := range frames[:3] {
		n := len(f)
		for ; n >= 255; n -= 255 {
			x = append(x, 255)
		}
		x = append(x, byte(n))
	}
	for _, f := range frames {
		x = append(x, f...)
	}
	// EBML: first size, then signed deltas.
	e := []byte{3}
	e = appendSize(e, 1, 0)
	for _, d := range []int64{299, -297} {
		v := d + 8191
		e = append(e, 0x40|byte(v>>8), byte(v))
	}
	for _, f := range frames {
		e = append(e, f...)
	}
	for name, c := range map[string]struct {
		b []byte
		l byte
	}{"xiph": {x, 1}, "ebml": {e, 3}} {
		got, err := unlace(c.b, c.l)
		if err != nil || len(got) != 4 {
			t.Fatalf("%s: %v %d", name, err, len(got))
		}
		for i := range frames {
			if !bytes.Equal(got[i], frames[i]) {
				t.Errorf("%s: frame %d differs", name, i)
			}
		}
	}
	got, err := unlace([]byte{2, 1, 2, 3, 4, 5, 6}, 2)
	if err != nil || len(got) != 3 || string(got[2]) != "\x05\x06" {
		t.Errorf("fixed: %v %q", err, got)
	}
	// One frame has no size fields in any lacing (#290).
	for _, l := range []byte{1, 2, 3} {
		got, err := unlace([]byte{0, 0x81, 2, 3, 4, 5}, l)
		if err != nil || len(got) != 1 || !bytes.Equal(got[0], []byte{0x81, 2, 3, 4, 5}) {
			t.Errorf("lacing %d, one frame: %v %v", l, err, got)
		}
	}
}

func FuzzReader(f *testing.F) {
	b, _ := os.ReadFile("testdata/small.webm")
	f.Add(b[:4000])
	f.Add(buildMKV([]testTrack{{num: 1, codec: "S_TEXT/UTF8", private: []byte{0x78, 0x9c, 3, 0, 0, 0, 0, 1},
		encodings: encodings(compression(1, 3, 0, nil), compression(0, 1, 3, []byte("hdr")))}},
		[]testBlock{{1, 0, []byte{0x78, 0x9c, 0x4b, 4, 0, 0, 0x62, 0, 0x62}}}))
	// 256 empty Xiph-laced frames behind a header-stripping prefix over
	// the cap.
	f.Add(buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8", encodings: compression(0, 1, 3, make([]byte, 300))}},
		[]testBlock{{1, 0, append([]byte{255}, make([]byte, 255)...)}}, 0x82))
	// A header-stripping prefix that is a whole zlib stream, undone
	// before zlib, behind 256 empty laced frames.
	f.Add(buildMKVFlags([]testTrack{{num: 1, codec: "S_TEXT/UTF8",
		encodings: encodings(compression(1, 1, 3, []byte{0x78, 0x9c, 3, 0, 0, 0, 0, 1}), compression(0, 1, 0, nil))}},
		[]testBlock{{1, 0, append([]byte{255}, make([]byte, 255)...)}}, 0x82))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			return
		}
		for i := 0; i < 10000; i++ {
			if _, err := r.ReadPacket(); err != nil {
				var te *TrackError
				if errors.As(err, &te) {
					continue // the reader stays usable after a TrackError
				}
				break
			}
		}
		r.Seek(0, time.Second)
		r.ReadPacket()
	})
}

// Audio frames shorter than the file's time unit share a time. Seek goes
// to the first of them, so going back to 0 reads the whole track (#130).
func TestSeekSameTime(t *testing.T) {
	ws := &memWS{}
	w := NewWriter(ws)
	w.AddTrack(media.Track{Codec: media.CodecPCM, SampleRate: 48000, Channels: 1, Timescale: 48000, PCM: media.PCMFormat{BitsPerSample: 16}})
	for i := range 1000 { // 16 samples each, a third of a millisecond
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 16, Duration: 16, Key: true, Data: binary.LittleEndian.AppendUint32(nil, uint32(i))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(ws.b))
	if err != nil {
		t.Fatal(err)
	}
	var pts []int64
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pts = append(pts, p.PTS)
	}
	if len(pts) != 1000 || pts[1] != pts[0] {
		t.Fatalf("%d packets, times %v", len(pts), pts[:min(4, len(pts))])
	}
	for _, target := range []time.Duration{0, time.Millisecond, 200 * time.Millisecond, time.Hour} {
		if err := r.Seek(1, target); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if i := binary.LittleEndian.Uint32(p.Data); int(i) != slices.Index(pts, p.PTS) {
			t.Errorf("seek %v: packet %d, but packet %d has the same time", target, i, slices.Index(pts, p.PTS))
		}
	}
}
