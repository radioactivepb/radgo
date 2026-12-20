package ogg

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
)

// limitFile writes an Opus stream with one packet of each size.
func limitFile(t *testing.T, sizes ...int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2})
	for i, n := range sizes {
		p := make([]byte, n)
		p[0] = 0xfc // CELT 20 ms, one frame
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestMaxPacketZeroMeansDefault is issue #103: zero MaxPacket means
// DefaultMaxPacket, not "refuse every packet".
func TestMaxPacketZeroMeansDefault(t *testing.T) {
	if DefaultMaxPacket != 16<<20 {
		t.Fatalf("DefaultMaxPacket = %d, want 16 MiB", DefaultMaxPacket)
	}
	b := limitFile(t, 100, 70000, 3)
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = 0
	if ps := readAll(t, r); len(ps) != 3 || len(ps[1].Data) != 70000 {
		t.Errorf("MaxPacket 0: %d packets", len(ps))
	}
}

// TestMaxPacketNegativeUnlimited is issue #108 (DECISIONS.md, 2026-12-09):
// zero MaxPacket still means DefaultMaxPacket, and a negative MaxPacket
// means no limit, so a packet over DefaultMaxPacket is read.
func TestMaxPacketNegativeUnlimited(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a 16 MiB packet")
	}
	// 4000 bytes over the default, not 1: the Writer drops the continued
	// flag when a packet's last page is shorter than PageSize and waits
	// for the next packet (a separate bug), and the Reader then drops the
	// start of the packet.
	const size = DefaultMaxPacket + 4000
	b := limitFile(t, 100, size, 3)
	for _, tc := range []struct {
		max  int
		want bool // the big packet is read
	}{{0, false}, {-1, true}} {
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.MaxPacket = tc.max
		var big bool
		for {
			p, err := r.ReadPacket()
			if err != nil {
				if err != io.EOF && tc.want {
					t.Errorf("MaxPacket %d: %v", tc.max, err)
				}
				break
			}
			big = big || len(p.Data) == size
		}
		if big != tc.want {
			t.Errorf("MaxPacket %d: packet of DefaultMaxPacket+4000 bytes read = %v, want %v", tc.max, big, tc.want)
		}
	}
}

// TestMaxPacketLimit checks a positive MaxPacket is still used as given.
func TestMaxPacketLimit(t *testing.T) {
	r, err := NewReader(bytes.NewReader(limitFile(t, 100, 70000, 3)))
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = 1000
	var err2 error
	for err2 == nil {
		_, err2 = r.ReadPacket()
	}
	if !strings.Contains(err2.Error(), "larger than 1000") {
		t.Fatalf("70000-byte packet under MaxPacket 1000: %v", err2)
	}
}

// pageCount writes n 20 ms Opus packets of size bytes with the given
// Writer settings and returns the number of audio pages written.
func pageCount(t *testing.T, size, n int, set func(*Writer)) int {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	set(w)
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2})
	for i := 0; i < n; i++ {
		p := make([]byte, size)
		p[0] = 0xfc
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	pr := NewPageReader(&buf)
	pages := 0
	for {
		pg, err := pr.ReadPage()
		if err != nil {
			break
		}
		if pg.Granule > 0 {
			pages++
		}
	}
	return pages
}

// TestWriterZeroPageSettings is the Writer half of issue #103: zero or
// negative PageSize and PageDuration mean DefaultPageSize and
// DefaultPageDuration, not a page per packet.
func TestWriterZeroPageSettings(t *testing.T) {
	if DefaultPageSize != 4096 || DefaultPageDuration != 1 {
		t.Fatalf("defaults %d, %v", DefaultPageSize, DefaultPageDuration)
	}
	// 100 packets of 100 bytes (2 s, 10 KB) take a few pages by default.
	want := pageCount(t, 100, 100, func(*Writer) {})
	if want < 2 || want > 5 {
		t.Fatalf("default settings: %d pages", want)
	}
	for _, v := range []int{0, -1} {
		if got := pageCount(t, 100, 100, func(w *Writer) { w.PageSize = v }); got != want {
			t.Errorf("PageSize %d: %d pages, default gives %d", v, got, want)
		}
		if got := pageCount(t, 100, 100, func(w *Writer) { w.PageDuration = float64(v) }); got != want {
			t.Errorf("PageDuration %d: %d pages, default gives %d", v, got, want)
		}
	}
	// A page per packet is still available with PageSize 1.
	if got := pageCount(t, 100, 100, func(w *Writer) { w.PageSize = 1 }); got < 100 {
		t.Errorf("PageSize 1: %d pages, want at least 100", got)
	}
}
