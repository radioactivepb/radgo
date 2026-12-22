package ogg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// rawPages builds an Ogg stream page by page, for files no Writer makes.
type rawPages struct {
	t   testing.TB
	buf bytes.Buffer
	w   *PageWriter
	seq map[uint32]uint32
}

func newRawPages(t testing.TB) *rawPages {
	p := &rawPages{t: t, seq: map[uint32]uint32{}}
	p.w = NewPageWriter(&p.buf)
	return p
}

// page writes one page holding the packets.
func (p *rawPages) page(flags uint8, serial uint32, granule int64, pkts ...[]byte) {
	p.t.Helper()
	pg := &Page{Flags: flags, Serial: serial, Granule: granule, Sequence: p.seq[serial]}
	p.seq[serial]++
	for _, b := range pkts {
		n := len(b)
		for ; n >= 255; n -= 255 {
			pg.Segments = append(pg.Segments, 255)
		}
		pg.Segments = append(pg.Segments, byte(n))
		pg.Data = append(pg.Data, b...)
	}
	if err := p.w.WritePage(pg); err != nil {
		p.t.Fatal(err)
	}
}

func opusHead1() []byte {
	h := append([]byte("OpusHead"), 1, 1)
	h = binary.LittleEndian.AppendUint16(h, 0)
	h = binary.LittleEndian.AppendUint32(h, 48000)
	return append(h, 0, 0, 0)
}

func opusTags() []byte { return append([]byte("OpusTags"), make([]byte, 8)...) }

// flacHead is the first packet of a FLAC stream that does not say how
// many header packets follow.
func flacHead() []byte {
	h := append([]byte{0x7f}, "FLAC\x01\x00\x00\x00fLaC"...)
	h = append(h, 0, 0, 0, 34)
	return append(h, make([]byte, 34)...)
}

// empty returns the packets of a page of 255 empty packets.
func empty() [][]byte { return make([][]byte, 255) }

// TestHeaderPacketsTotal is issue #103: every header packet was bounded,
// their sum was not, so about one byte of file for a header packet took
// some 30 bytes of memory without end.
func TestHeaderPacketsTotal(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, flacHead())
	const pages = 1000 // 255000 header packets, 290 KB
	for i := 0; i < pages; i++ {
		p.page(0, 1, 0, empty()...)
	}
	b := p.buf.Bytes()
	_, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: 100})
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
		t.Fatalf("NewReaderOptions = %v, want ErrTooLarge", err)
	}
	r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: -1})
	if err != nil {
		t.Fatalf("with no limit: %v", err)
	}
	if n := len(r.order[0].headers); n != 1+pages*255 {
		t.Fatalf("with no limit: %d header packets", n)
	}
}

// TestStreamsTotal: the header packets of many streams count together,
// and so do the streams themselves, also the ones that are skipped.
func TestStreamsTotal(t *testing.T) {
	large := append(opusHead1(), make([]byte, 60000)...)
	for _, tc := range []struct {
		name     string
		n        int
		first    []byte
		tooLarge bool
	}{
		{"large headers", 200, large, false},
		{"larger headers", 300, large, true},
		{"unfinished", 17000, opusHead1(), true},
		{"skipped", 17000, []byte("Skeleton?"), true},
	} {
		p := newRawPages(t)
		p.page(FlagBOS, 1<<20, 0, opusHead1()) // never complete, so NewReader reads on
		for i := 0; i < tc.n; i++ {
			p.page(FlagBOS, uint32(i), 0, tc.first)
		}
		for i := 0; i < tc.n; i++ {
			p.page(0, uint32(i), 0, opusTags())
		}
		for _, max := range []int{64 << 10, math.MaxInt} {
			_, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: max})
			if want := tc.tooLarge && max < math.MaxInt; errors.Is(err, ErrTooLarge) != want || !want && err != nil {
				t.Errorf("%s, MaxPacket %d: %v, want ErrTooLarge %v", tc.name, max, err, want)
			}
		}
	}
}

// TestLongChain: a radio recording of many songs is read whole, also with
// a small MaxPacket and with headers that add up to more than the limit
// (cover art): the songs come one after the other. Every other song has
// no EOS page and ends inside a packet.
func TestLongChain(t *testing.T) {
	// Data packets for 1 KB, so a song is larger than what it costs.
	short := [][]byte{append([]byte{0xfc}, make([]byte, 1000)...), {0xfc, 1}}
	for _, tc := range []struct{ songs, art, max int }{
		{17500, 0, 1275}, // over 16 MiB / streamCost
		{400, 60000, 64 << 10},
	} {
		p := newRawPages(t)
		head := append(opusHead1(), make([]byte, tc.art)...)
		for i := 0; i < tc.songs; i++ {
			p.page(FlagBOS, uint32(i), 0, head)
			p.page(0, uint32(i), 0, opusTags())
			if i%2 == 0 {
				p.page(0, uint32(i), 960*2, short...)
				pg := &Page{Serial: uint32(i), Granule: -1, Segments: []byte{255, 255, 255}, Data: make([]byte, 765)}
				if err := p.w.WritePage(pg); err != nil {
					t.Fatal(err)
				}
			} else {
				p.page(FlagEOS, uint32(i), 960*2, short...)
			}
		}
		r, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: tc.max})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if n := len(drain(t, r)); n != tc.songs*2 || len(r.Tracks()) != tc.songs {
				t.Fatalf("%d packets, %d tracks", n, len(r.Tracks()))
			}
			if err := r.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			if len(r.cur) > 1 {
				t.Fatalf("%d streams of the group after a Seek", len(r.cur))
			}
		}
	}
}

// TestManyGroups: streams of earlier groups count by what they take over
// the size of the file, so a small file of many tiny ones is refused.
func TestManyGroups(t *testing.T) {
	p := newRawPages(t)
	for i := 0; i < 20000; i++ {
		p.page(FlagBOS, uint32(i), 0, opusHead1())
		p.page(0, uint32(i), 0, opusTags())
	}
	r, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: 1275})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadPacket(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadPacket = %v, want ErrTooLarge", err)
	}
}

// TestRaisedMaxPacket: headers read under a larger MaxPacket do not count
// against a smaller one set later.
func TestRaisedMaxPacket(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1<<20, 0, opusHead1())
	p.page(0, 1<<20, 0, opusTags())
	p.page(FlagEOS, 1<<20, 960, []byte{0xfc})
	const n = 300
	head := append(opusHead1(), make([]byte, 60000)...)
	for i := 0; i < n; i++ {
		p.page(FlagBOS, uint32(i), 0, head)
	}
	for i := 0; i < n; i++ {
		p.page(0, uint32(i), 0, opusTags())
	}
	r, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: 64 << 10})
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = DefaultMaxPacket
	drain(t, r)
	r.MaxPacket = 64 << 10
	if err := r.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if len(drain(t, r)) != 1 || len(r.Tracks()) != n+1 {
		t.Fatalf("%d tracks", len(r.Tracks()))
	}
}

// TestFlushedPackets: a stream does not keep the array its packets
// waited in, which a small file could make large for each of many
// streams.
func TestFlushedPackets(t *testing.T) {
	p := newRawPages(t)
	for i := uint32(0); i < 4; i++ {
		p.page(FlagBOS, i, 0, opusHead1())
		p.page(0, i, 0, opusTags())
		for j := 0; j < 20; j++ {
			p.page(0, i, -1, empty()...)
		}
		if i%2 == 0 {
			p.page(0, i, 960, empty()...) // no EOS page
		} else {
			p.page(FlagEOS, i, 960, []byte{0xfc})
		}
	}
	r, err := NewReader(bytes.NewReader(p.buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	drain(t, r)
	for i, s := range r.order {
		if cap(s.pending) > 1<<10 {
			t.Errorf("stream %d keeps an array for %d packets", i, cap(s.pending))
		}
	}
}

// TestPendingTotal: data packets that never get a granule position are
// kept until one comes, so they are bounded together as well. A Seek
// makes the Reader usable again.
func TestPendingTotal(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	p.page(0, 1, 960, []byte{0xfc, 1})
	for i := 0; i < 1000; i++ {
		p.page(0, 1, -1, empty()...)
	}
	r, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if pk, err := r.ReadPacket(); err != nil || len(pk.Data) != 2 {
			t.Fatalf("first packet: %v, %v", pk, err)
		}
		if _, err := r.ReadPacket(); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("ReadPacket = %v, want ErrTooLarge", err)
		}
		if err := r.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// TestQueueWhileOpening: a stream that never completes its headers does
// not make NewReader load the packets of the others, and none are lost.
func TestQueueWhileOpening(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(FlagBOS, 2, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	const pages = 2000
	for i := 0; i < pages; i++ {
		p.page(0, 1, int64(i), empty()...)
	}
	r, err := NewReaderOptions(bytes.NewReader(p.buf.Bytes()), &ReaderOptions{MaxPacket: 100})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.queue); n > minHold/packetCost+255 {
		t.Errorf("NewReader queued %d packets", n)
	}
	if n := len(drain(t, r)); n != pages*255 {
		t.Errorf("read %d packets, want %d", n, pages*255)
	}
}

// TestManySmallPages: a packet over many small pages is not copied whole
// for every page.
func TestManySmallPages(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	const pages = 4000 // of 255 bytes: 1 MB
	seg := make([]byte, 255)
	for i := 0; i < pages; i++ {
		pg := &Page{Serial: 1, Granule: -1, Segments: []byte{255}, Data: seg}
		if i > 0 {
			pg.Flags = FlagContinued
		}
		if i == pages-1 {
			pg.Granule = 960
			pg.Segments = []byte{255, 0}
		}
		if err := p.w.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
	r, err := NewReader(bytes.NewReader(p.buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	pk, err := r.ReadPacket()
	runtime.ReadMemStats(&m1)
	if err != nil || len(pk.Data) != pages*255 {
		t.Fatalf("%d bytes, %v", len(pk.Data), err)
	}
	if n := m1.TotalAlloc - m0.TotalAlloc; n > 32<<20 {
		t.Errorf("allocated %d MB for a packet of 1 MB", n>>20)
	}
}

// TestRestartKeepsReader: a Seek to the start made a new Reader, which
// reset MaxPacket to the default and added the later groups of a chained
// file to the tracks again.
func TestRestartKeepsReader(t *testing.T) {
	b := append(opusFile(t, 100, 1), opusFile(t, 100, 2)...)
	r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: 500})
	if err != nil {
		t.Fatal(err)
	}
	want := drain(t, r)
	for i := 0; i < 3; i++ {
		if err := r.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		if r.MaxPacket != 500 || len(r.Tracks()) != 2 {
			t.Fatalf("after Seek: MaxPacket %d, %d tracks", r.MaxPacket, len(r.Tracks()))
		}
		got := drain(t, r)
		if len(got) != len(want) || len(r.Tracks()) != 2 {
			t.Fatalf("pass %d: %d packets of %d, %d tracks", i, len(got), len(want), len(r.Tracks()))
		}
		for j := range got {
			if got[j].Track != want[j].Track || got[j].PTS != want[j].PTS || got[j].Pos != want[j].Pos || !bytes.Equal(got[j].Data, want[j].Data) {
				t.Fatalf("pass %d: packet %d differs", i, j)
			}
		}
	}
	r.MaxPacket = 300 // the packets are 400 bytes
	if err := r.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadPacket(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadPacket under MaxPacket 300 = %v", err)
	}
}

// TestRestartLowerMaxPacket: MaxPacket applies to later packets only, so
// lowering it does not make a Seek to the start fail on header packets
// that were read before, on one page or over several.
func TestRestartLowerMaxPacket(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, -1, opusHead1()) // -1: Seek then goes to the start
	tags := append(opusTags(), make([]byte, 5000)...)
	p.page(0, 1, -1, tags)
	p.page(0, 1, 960, []byte{0xfc, 1})
	p.page(FlagBOS|FlagEOS, 2, 0, []byte("skipped"))
	p.page(FlagBOS, 3, 0, opusHead1())
	cut := 255 * 9
	pg := &Page{Serial: 3, Granule: -1, Segments: bytes.Repeat([]byte{255}, 9), Data: tags[:cut]}
	if err := p.w.WritePage(pg); err != nil {
		t.Fatal(err)
	}
	p.page(FlagContinued, 3, 960, tags[cut:], []byte{0xfc, 2}, make([]byte, 200))
	r, err := NewReader(bytes.NewReader(p.buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		ps := drain(t, r)
		if len(ps) != 3 || ps[0].Data[1] != 1 || ps[1].Data[1] != 2 || len(ps[2].Data) != 200 {
			t.Fatalf("pass %d: %v", i, ps)
		}
		r.MaxPacket = 200
		if err := r.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSeekUnfinishedHeaders: seeking back does not add a stream whose
// headers never complete a second time.
func TestSeekUnfinishedHeaders(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(FlagBOS, 2, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	p.page(FlagEOS, 1, 960, []byte{0xfc})
	r, err := NewReader(bytes.NewReader(p.buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if n := len(drain(t, r)); n != 1 || len(r.Tracks()) != 2 || len(r.order) != 2 {
			t.Fatalf("pass %d: %d packets, %d tracks, %d streams", i, n, len(r.Tracks()), len(r.order))
		}
		if err := r.Seek(1, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSeekFromOffset: a source that does not stand at its start when the
// Reader is made is rewound to there, not to its first byte.
func TestSeekFromOffset(t *testing.T) {
	front := opusFile(t, 50, 1)
	src := bytes.NewReader(append(front, opusFile(t, 1000, 2)...))
	if _, err := src.Seek(int64(len(front)), io.SeekStart); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(src)
	if err != nil {
		t.Fatal(err)
	}
	all := drain(t, r)
	for _, at := range []time.Duration{0, 10 * time.Second} {
		if err := r.Seek(1, at); err != nil {
			t.Fatal(err)
		}
		ps := drain(t, r)
		if len(ps) == 0 || len(r.Tracks()) != 1 {
			t.Fatalf("Seek %v: %d packets, %d tracks", at, len(ps), len(r.Tracks()))
		}
		w := all[len(all)-len(ps)]
		if ps[0].Data[3] != 2 || ps[0].Pos != w.Pos || !bytes.Equal(ps[0].Data, w.Data) {
			t.Fatalf("Seek %v: first packet %d at %d, want %d", at, ps[0].Data[3], ps[0].Pos, w.Pos)
		}
	}
}

// FuzzReaderHeld checks that a hostile file cannot make the Reader hold
// more than its limits, whatever it does.
func FuzzReaderHeld(f *testing.F) {
	p := newRawPages(f)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(FlagBOS, 2, 0, flacHead())
	p.page(FlagBOS, 3, 0, []byte("other"))
	p.page(0, 1, 0, opusTags())
	p.page(0, 2, 0, []byte{0x84, 0, 0, 0})
	p.page(0, 1, -1, []byte{0xfc}, []byte{0xfc})
	p.page(FlagEOS, 1, 1920, []byte{0xfc})
	p.page(FlagEOS, 2, 4096, []byte{0xff, 0xf8, 0xc9, 0x08, 0, 0})
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	p.page(FlagEOS, 1, 960, []byte{0xfc})
	f.Add(p.buf.Bytes(), 1000)
	f.Fuzz(func(t *testing.T, b []byte, limit int) {
		b = resum(b)
		r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: limit})
		if err != nil {
			return
		}
		tracks := 0
		for pass := 0; pass < 3; pass++ {
			for {
				_, err := r.ReadPacket()
				if err == io.EOF {
					break
				}
				if err != nil && (r.failed != nil || !errors.Is(err, ErrTooLarge)) {
					break
				}
				var held, past int64
				for _, s := range r.order {
					if s.held != s.holds() {
						t.Fatalf("a stream holds %d, counted as %d", s.holds(), s.held)
					}
					if s.past {
						past += s.held
					} else {
						held += s.held
					}
				}
				if held != r.held || past != r.pastHeld {
					t.Fatalf("held %d and %d, the streams add up to %d and %d", r.held, r.pastHeld, held, past)
				}
				if l := r.holdLimit(); err == nil && l >= 0 && held+max(0, past-r.farthest) > l {
					t.Fatalf("holds %d bytes and %d of earlier groups, limit %d", held, past, l)
				}
			}
			if len(r.Tracks()) < tracks {
				t.Fatalf("%d tracks, then %d", tracks, len(r.Tracks()))
			}
			tracks = len(r.Tracks())
			if err := r.Seek(0, time.Duration(pass)*time.Millisecond); err != nil {
				return
			}
		}
	})
}

// resum gives every page of b that its lacing table can reach a right
// checksum, so the fuzzer gets past it.
func resum(b []byte) []byte {
	b = append([]byte(nil), b...)
	for i := 0; i+27 <= len(b); {
		if string(b[i:i+4]) != "OggS" || i+27+int(b[i+26]) > len(b) {
			i++
			continue
		}
		n := 27 + int(b[i+26])
		for _, s := range b[i+27 : i+n] {
			n += int(s)
		}
		if i+n > len(b) {
			i++
			continue
		}
		clear(b[i+22 : i+26])
		binary.LittleEndian.PutUint32(b[i+22:], crcUpdate(0, b[i:i+n]))
		i += n
	}
	return b
}
