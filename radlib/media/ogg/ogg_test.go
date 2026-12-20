package ogg

import (
	"bytes"
	"io"
	"os"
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

func open(t *testing.T, name string) *Reader {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestOpusFile(t *testing.T) {
	r := open(t, "sine10ms.opus")
	tr := r.Tracks()
	if len(tr) != 1 || tr[0].Codec != media.CodecOpus || tr[0].Channels != 1 || tr[0].CodecDelay != 312 {
		t.Fatalf("tracks %+v", tr)
	}
	if tr[0].Duration != 146400 { // 3.05 s at 48 kHz
		t.Errorf("duration %d", tr[0].Duration)
	}
	ps := readAll(t, r)
	if len(ps) != 306 {
		t.Fatalf("%d packets", len(ps))
	}
	last := ps[len(ps)-1]
	if last.PTS != 146400 || last.Duration != 312 {
		t.Errorf("last packet pts %d duration %d", last.PTS, last.Duration)
	}
}

func TestVorbisFile(t *testing.T) {
	r := open(t, "sine.ogg")
	tr := r.Tracks()[0]
	if tr.Codec != media.CodecVorbis || tr.SampleRate != 44100 {
		t.Fatalf("track %+v", tr)
	}
	h, err := XiphUnlace(tr.CodecPrivate)
	if err != nil || len(h) != 3 || h[0][0] != 1 || h[1][0] != 3 || h[2][0] != 5 {
		t.Fatalf("headers %v", err)
	}
	ps := readAll(t, r)
	end := ps[len(ps)-1].PTS + ps[len(ps)-1].Duration
	if end != tr.Duration || end != 52920 {
		t.Errorf("end %d, duration %d", end, tr.Duration)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"sine10ms.opus", "sine.ogg"} {
		r := open(t, name)
		in := readAll(t, r)
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.PageDuration = 0.25
		tr := r.Tracks()[0]
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
		for _, p := range in {
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r2, err := NewReader(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(r2.Tracks()[0].CodecPrivate, tr.CodecPrivate) || r2.Tracks()[0].Duration != tr.Duration {
			t.Errorf("%s: track changed: %+v", name, r2.Tracks()[0])
		}
		out := readAll(t, r2)
		if len(out) != len(in) {
			t.Fatalf("%s: %d packets, want %d", name, len(out), len(in))
		}
		for i := range in {
			if out[i].PTS != in[i].PTS || out[i].Duration != in[i].Duration || !bytes.Equal(out[i].Data, in[i].Data) {
				t.Fatalf("%s: packet %d: %d/%d, want %d/%d", name, i, out[i].PTS, out[i].Duration, in[i].PTS, in[i].Duration)
			}
		}
	}
}

func TestBigPacketsSpanPages(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2})
	sizes := []int{1, 254, 255, 256, 510, 20000, 70000, 3}
	for i, n := range sizes {
		p := make([]byte, n)
		p[0] = 0xfc // CELT 20 ms, one frame
		for j := 1; j < n; j++ {
			p[j] = byte(i + j)
		}
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	ps := readAll(t, r)
	if len(ps) != len(sizes) {
		t.Fatalf("%d packets", len(ps))
	}
	for i, p := range ps {
		if len(p.Data) != sizes[i] || p.PTS != int64(i)*960 {
			t.Errorf("packet %d: size %d pts %d", i, len(p.Data), p.PTS)
		}
	}
}

func TestSeek(t *testing.T) {
	// Write a long stream with small pages so seeking bisects.
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageDuration = 0.1
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312})
	pkt := make([]byte, 400)
	pkt[0] = 0xf8               // CELT FB 20 ms mono
	for i := 0; i < 3000; i++ { // 60 s
		pkt[1] = byte(i)
		pkt[2] = byte(i >> 8)
		w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: pkt})
	}
	w.Close()
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if d := media.ToDuration(r.Tracks()[0].Duration, 48000); d != 60*time.Second-312*time.Second/48000 {
		t.Errorf("duration %v", d)
	}
	for _, target := range []time.Duration{0, 10 * time.Millisecond, 7 * time.Second, 33*time.Second + 123*time.Millisecond, 59 * time.Second, 70 * time.Second} {
		if err := r.Seek(1, target); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if target >= 60*time.Second {
			if err != io.EOF && p.PTS < 2990*960 {
				t.Errorf("seek past end: pts %d err %v", p.PTS, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		idx := int(p.Data[1]) | int(p.Data[2])<<8
		if int64(idx)*960 != p.PTS {
			t.Fatalf("seek %v: packet %d has pts %d", target, idx, p.PTS)
		}
		// The packet must start at or before target-80ms+preskip and
		// within a page (0.1 s) plus a packet of it.
		goal := media.FromDuration(max(target-80*time.Millisecond, 0), 48000) + 312
		if p.PTS > goal || goal-p.PTS > 48000/10+2*960 {
			t.Errorf("seek %v: got pts %d, goal %d", target, p.PTS, goal)
		}
	}
}

func TestOpusPacketSamples(t *testing.T) {
	for _, c := range []struct {
		p []byte
		n int64
	}{
		{[]byte{0x00}, 480}, {[]byte{0x08}, 960}, {[]byte{0x18}, 2880},
		{[]byte{0x60}, 480}, {[]byte{0x80}, 120}, {[]byte{0xf8}, 960},
		{[]byte{0xf9}, 1920}, {[]byte{0x1b, 0x02}, 5760}, {[]byte{0x1b, 0x03}, -1},
		{[]byte{0x83, 0x30}, 5760}, {[]byte{0x03}, -1}, {nil, -1},
	} {
		if got := OpusPacketSamples(c.p); got != c.n {
			t.Errorf("%x: %d, want %d", c.p, got, c.n)
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, n := range []string{"sine10ms.opus", "sine.ogg"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(b[:min(len(b), 6000)])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			return
		}
		for i := 0; i < 10000; i++ {
			if _, err := r.ReadPacket(); err != nil {
				break
			}
		}
		r.Seek(0, time.Second)
		r.ReadPacket()
	})
}
