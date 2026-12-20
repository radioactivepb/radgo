package ogg

import (
	"bytes"
	"io"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// opusFile writes n 20 ms Opus packets, 0.1 s pages, whose bytes 1 and
// 2 number the packet and byte 3 is tag.
func opusFile(t *testing.T, n int, tag byte) []byte {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageDuration = 0.1
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312})
	pkt := make([]byte, 400)
	pkt[0] = 0xf8
	pkt[3] = tag
	for i := 0; i < n; i++ {
		pkt[1], pkt[2] = byte(i), byte(i>>8)
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: pkt}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func drain(t *testing.T, r *Reader) []media.Packet {
	var out []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
}

// Issue #400: a stream's state was dropped at its EOS page, so after
// reading to the end a Seek gave no packets (every later page was a stray
// page).
func TestSeekAfterEOS(t *testing.T) {
	r, err := NewReader(bytes.NewReader(opusFile(t, 3000, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(drain(t, r)); n != 3000 {
		t.Fatalf("first pass read %d packets", n)
	}
	for _, target := range []time.Duration{30 * time.Second, 0, 59 * time.Second} {
		if err := r.Seek(1, target); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatalf("after reading to EOF, Seek(1, %v) then ReadPacket: %v", target, err)
		}
		i := time.Duration(int(p.Data[1])|int(p.Data[2])<<8) * 20 * time.Millisecond
		if i > target || target-i > time.Second {
			t.Errorf("Seek(1, %v): first packet at %v", target, i)
		}
		drain(t, r)
	}
}

// Seeking back into the first group of a chained file after reading it
// all: the first group's pages are read again, and the second group's
// BOS pages resume its stream rather than adding a track.
func TestSeekChainedAfterEOS(t *testing.T) {
	f := append(opusFile(t, 500, 1), opusFile(t, 500, 2)...)
	r, err := NewReader(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(drain(t, r)); n != 1000 {
		t.Fatalf("first pass read %d packets", n)
	}
	if len(r.Tracks()) != 2 {
		t.Fatalf("%d tracks, want 2", len(r.Tracks()))
	}
	if err := r.Seek(1, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	ps := drain(t, r)
	count := map[int]int{}
	for _, p := range ps {
		if int(p.Data[3]) != p.Track {
			t.Fatalf("packet of group %d on track %d", p.Data[3], p.Track)
		}
		count[p.Track]++
	}
	if count[1] < 200 || count[1] > 260 || count[2] != 500 || len(r.Tracks()) != 2 {
		t.Fatalf("after Seek(1, 5s): %v packets per track, %d tracks; want about 250 of track 1, 500 of track 2, 2 tracks", count, len(r.Tracks()))
	}
}
