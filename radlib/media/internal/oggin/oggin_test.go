package oggin

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// opus returns an Ogg file with n packets of 5,000 bytes.
func opus(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	w := ogg.NewWriter(&b)
	id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecOpus, Channels: 1, SampleRate: 48000, Timescale: 48000})
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		p := make([]byte, 5000)
		p[0] = 0xf8
		if err := w.WritePacket(media.Packet{Track: id, PTS: int64(i) * 960, DTS: int64(i) * 960, Duration: 960, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestLongFile reads more than MaxHeader in all, and seeks through it.
func TestLongFile(t *testing.T) {
	file := opus(t, 8000)
	if len(file) < MaxHeader {
		t.Fatal(len(file))
	}
	for _, in := range []io.Reader{bytes.NewReader(file), io.MultiReader(bytes.NewReader(file))} {
		r, err := NewReader(in)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := in.(io.Seeker); ok {
			for _, at := range []time.Duration{159 * time.Second, 0, 80 * time.Second, 0} {
				if err := r.Seek(0, at); err != nil {
					t.Fatal(err)
				}
				p, err := r.ReadPacket()
				if d := at - media.ToDuration(p.PTS, 48000); err != nil || d < 0 || d > time.Second {
					t.Errorf("Seek(%v): %v, %v", at, media.ToDuration(p.PTS, 48000), err)
				}
			}
			if err := r.Seek(0, -time.Second); err != nil {
				t.Fatal(err)
			}
		}
		n := 0
		for ; err == nil; n++ {
			_, err = r.ReadPacket()
		}
		if n != 8001 || err != io.EOF {
			t.Errorf("%d packets, %v", n-1, err)
		}
	}
}

// pages is a stream of pages without an end, after a file.
type pages struct {
	buf  bytes.Buffer
	page ogg.Page
	read int
}

func (e *pages) Read(p []byte) (int, error) {
	if e.buf.Len() == 0 {
		if err := ogg.NewPageWriter(&e.buf).WritePage(&e.page); err != nil {
			return 0, err
		}
		e.page.Sequence++
	}
	n, err := e.buf.Read(p)
	e.read += n
	return n, err
}

// TestEndless has headers, and pages of no known stream, without an end.
func TestEndless(t *testing.T) {
	head := opus(t, 1)
	head = head[:bytes.LastIndex(head, []byte("OggS"))]
	comment := head[:bytes.LastIndex(head, []byte("OggS"))]
	for _, c := range []struct {
		name  string
		start []byte
		page  ogg.Page
		most  int // bytes
	}{
		{"strangers", head, ogg.Page{Serial: 9, Segments: []byte{200}, Data: make([]byte, 200)}, 1 << 20},
		{"large strangers", head, ogg.Page{Serial: 9, Segments: bytes.Repeat([]byte{255}, 255), Data: make([]byte, 255*255)}, MaxHeader},
		{"strangers in the header", comment, ogg.Page{Serial: 9, Segments: []byte{200}, Data: make([]byte, 200)}, 1 << 20},
		{"empty packets", head, ogg.Page{Serial: 9, Segments: make([]byte, 255)}, 1 << 20},
	} {
		e := &pages{page: c.page}
		r, err := NewReader(io.MultiReader(bytes.NewReader(c.start), e))
		for err == nil {
			_, err = r.ReadPacket()
		}
		if !errors.Is(err, ErrTooMuch) || !IsTooLarge(err) || IsFormat(err) || e.read > c.most {
			t.Errorf("%s: %v after %d bytes", c.name, err, e.read)
		}
	}
	if _, err := NewReader(bytes.NewReader([]byte("something else"))); !IsFormat(err) || IsTooLarge(err) {
		t.Errorf("not an Ogg file: %v", err)
	}
}
