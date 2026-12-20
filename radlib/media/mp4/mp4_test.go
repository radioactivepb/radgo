package mp4

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/media"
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

func openSmall(t *testing.T) *Reader {
	b, err := os.ReadFile("testdata/small.mp4")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSmall(t *testing.T) {
	r := openSmall(t)
	tr := r.Tracks()
	if len(tr) != 2 || tr[0].Codec != media.CodecH264 || tr[0].Width != 64 || tr[0].Height != 48 || len(tr[0].CodecPrivate) < 7 ||
		tr[1].Codec != media.CodecAAC || tr[1].SampleRate != 44100 || tr[1].Channels != 1 || tr[1].CodecDelay != 1024 {
		t.Fatalf("tracks %+v", tr)
	}
	for _, x := range tr {
		if d := media.ToDuration(x.Duration, x.Timescale); d != 3*time.Second {
			t.Errorf("track %d duration %v", x.ID, d)
		}
	}
	ps := readAll(t, r)
	n := map[int]int{}
	for _, p := range ps {
		n[p.Track]++
		if p.DTS > p.PTS {
			t.Fatalf("dts %d > pts %d", p.DTS, p.PTS)
		}
	}
	if n[1] != 30 || n[2] != 131 {
		t.Errorf("packets %v", n)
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

type onlyWriter struct{ w io.Writer }

func (o onlyWriter) Write(p []byte) (int, error) { return o.w.Write(p) }

type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

func TestRoundTrip(t *testing.T) {
	r := openSmall(t)
	in := readAll(t, r)
	for _, mode := range []string{"progressive", "fragmented", "stream"} {
		ws := &memWS{}
		var bb bytes.Buffer
		var w *Writer
		switch mode {
		case "progressive":
			w = NewWriter(ws)
		case "fragmented":
			w = NewWriter(ws)
			w.Fragmented = true
		case "stream":
			w = NewWriter(onlyWriter{&bb})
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
		data := ws.b
		if mode == "stream" {
			data = bb.Bytes()
		}
		for _, streamRead := range []bool{false, true} {
			var src io.Reader = bytes.NewReader(data)
			if streamRead {
				if mode == "progressive" {
					continue
				}
				src = onlyReader{src}
			}
			r2, err := NewReader(src)
			if err != nil {
				t.Fatal(mode, err)
			}
			for i, tr := range r2.Tracks() {
				o := r.Tracks()[i]
				if tr.Codec != o.Codec || !bytes.Equal(tr.CodecPrivate, o.CodecPrivate) || tr.CodecDelay != o.CodecDelay ||
					tr.Width != o.Width || tr.SampleRate != o.SampleRate || tr.Channels != o.Channels || tr.Timescale != o.Timescale {
					t.Errorf("%s: track %d changed: %+v", mode, i, tr)
				}
				if mode == "progressive" && tr.Duration != o.Duration {
					t.Errorf("%s: track %d duration %d, want %d", mode, i, tr.Duration, o.Duration)
				}
			}
			out := readAll(t, r2)
			if len(out) != len(in) {
				t.Fatalf("%s: %d packets, want %d", mode, len(out), len(in))
			}
			// Compare per track (fragments regroup samples).
			byTrack := func(ps []media.Packet) map[int][]media.Packet {
				m := map[int][]media.Packet{}
				for _, p := range ps {
					m[p.Track] = append(m[p.Track], p)
				}
				return m
			}
			a, b := byTrack(in), byTrack(out)
			for id := range a {
				for i := range a[id] {
					x, y := a[id][i], b[id][i]
					if x.PTS != y.PTS || x.Key != y.Key || !bytes.Equal(x.Data, y.Data) {
						t.Fatalf("%s: track %d sample %d: pts %d key %v, want %d %v", mode, id, i, y.PTS, y.Key, x.PTS, x.Key)
					}
				}
			}
		}
	}
}

func TestSeek(t *testing.T) {
	r := openSmall(t)
	for _, c := range []struct {
		t    time.Duration
		want time.Duration
	}{{0, 0}, {900 * time.Millisecond, 0}, {1 * time.Second, time.Second}, {2500 * time.Millisecond, 2 * time.Second}, {9 * time.Second, 2 * time.Second}} {
		if err := r.Seek(1, c.t); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if got := media.ToDuration(p.PTS, r.Tracks()[0].Timescale); p.Track != 1 || !p.Key || got != c.want {
			t.Errorf("seek %v: track %d key %v at %v, want %v", c.t, p.Track, p.Key, got, c.want)
		}
	}
}

func FuzzReader(f *testing.F) {
	b, _ := os.ReadFile("testdata/small.mp4")
	f.Add(b)
	var frag memWS
	w := NewWriter(&frag)
	w.Fragmented = true
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1})
	for i := 0; i < 20; i++ {
		w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: []byte{0xf8, byte(i)}})
	}
	w.Close()
	f.Add(frag.b)
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, stream := range []bool{false, true} {
			var src io.Reader = bytes.NewReader(b)
			if stream {
				src = onlyReader{src}
			}
			r, err := NewReader(src)
			if err != nil {
				continue
			}
			for i := 0; i < 5000; i++ {
				if _, err := r.ReadPacket(); err != nil {
					break
				}
			}
			r.Seek(0, time.Second)
		}
	})
}
