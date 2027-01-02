package ogg

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"slices"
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

func fresh(t *testing.T, f []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	return r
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

// TestTheoraBeforeStart is the same for Theora, whose first key frame is
// often alone on its page. A copy has the same times.
func TestTheoraBeforeStart(t *testing.T) {
	write := func(from int64) []byte {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.PageSize = 250
		id, err := w.AddTrack(theoraTrack())
		if err != nil {
			t.Fatal(err)
		}
		for i := range int64(40) {
			b := make([]byte, 100)
			if i%16 != 0 {
				b[0] = 0x40
			} else {
				b = append(b, b...)
			}
			b[1] = byte(i)
			if err := w.WritePacket(media.Packet{Track: id, PTS: from + i, Data: b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for _, from := range []int64{0, -1, -2, -3, -4, -10, -39, -40, -60} {
		r, err := NewReader(bytes.NewReader(write(from)))
		if err != nil {
			t.Fatal(err)
		}
		all := drain(t, r)
		if len(all) != 40 {
			t.Fatalf("from %d: %d frames", from, len(all))
		}
		for i, p := range all {
			if p.PTS != from+int64(i) {
				t.Errorf("from %d: frame %d at %d", from, i, p.PTS)
			}
		}
		for i := range all {
			// Between two frames, also below 0.
			at := time.Duration(from+int64(i))*40*time.Millisecond + 15*time.Millisecond
			if err := r.Seek(1, at); err != nil {
				t.Fatal(err)
			}
			got := first(t, r)
			if j := int(got.Data[1]); j > i || got.PTS != all[j].PTS {
				t.Errorf("from %d: Seek to frame %d gives %d at %d", from, i, j, got.PTS)
			}
		}
	}
}

// TestSeekOtherTrack: a Seek gives the packets of the other track the times
// that they had before, also when only its last page is left.
func TestSeekOtherTrack(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageDuration = 0.1
	for range 2 {
		if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312}); err != nil {
			t.Fatal(err)
		}
	}
	const n, from = 12, -7000
	for i := range int64(n) {
		for id := 2; id > 0; id-- {
			if err := w.WritePacket(media.Packet{Track: id, PTS: from + i*960, Data: []byte{0xf8, byte(i), 0}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for at := -300; at < 200; at += 7 {
		for id := 1; id <= 2; id++ {
			if err := r.Seek(id, time.Duration(at)*time.Millisecond); err != nil {
				t.Fatal(err)
			}
			for _, p := range drain(t, r) {
				if want := from + int64(p.Data[1])*960; p.PTS != want {
					t.Fatalf("Seek(%d, %d ms): packet %d of track %d at %d, want %d", id, at, p.Data[1], p.Track, p.PTS, want)
				}
			}
		}
	}
}

// TestSameSerial seeks in a chained file whose groups have the same serial
// number, once the second group is known.
func TestSameSerial(t *testing.T) {
	const n = 2000 // more than Seek reads without a search
	one := opusFile(t, n, 1)
	two := bytes.Clone(opusFile(t, n, 2))
	var f bytes.Buffer
	f.Write(one)
	pr, pw := NewPageReader(bytes.NewReader(two)), NewPageWriter(&f)
	serial := binary.LittleEndian.Uint32(one[14:])
	for {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pg.Serial = serial
		if err := pw.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
	r, err := NewReader(bytes.NewReader(f.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	seek := func(id, packet int) {
		t.Helper()
		if err := r.Seek(id, time.Duration(packet)*20*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		p := first(t, r)
		if i := int(p.Data[1]) | int(p.Data[2])<<8; int(p.Data[3]) != id || p.Track != id || i > packet || i < packet-15 {
			t.Errorf("Seek(%d, packet %d) goes to packet %d of %d", id, packet, i, p.Data[3])
		}
	}
	if all := drain(t, r); len(r.Tracks()) != 2 {
		t.Fatalf("%d packets, %d tracks", len(all), len(r.Tracks()))
	}
	// At the end of the first group and past it, the second one follows.
	for _, r := range []*Reader{r, fresh(t, f.Bytes())} {
		for _, at := range []time.Duration{n * 20 * time.Millisecond, time.Hour} {
			if err := r.Seek(1, at); err != nil {
				t.Fatal(err)
			}
			all := drain(t, r)
			for _, p := range all {
				if p.Track > 2 || int(p.Data[3]) != p.Track {
					t.Fatalf("Seek(1, %v): packet of group %d on track %d", at, p.Data[3], p.Track)
				}
			}
			if len(all) > n+10 || len(r.Tracks()) > 2 {
				t.Errorf("Seek(1, %v): %d packets, %d tracks", at, len(all), len(r.Tracks()))
			}
		}
	}
	for i := 0; i < n; i += 97 {
		seek(1, i)
		seek(2, i)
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

// TestTheoraSeekTimes: a frame has the same time after a Seek as before, and
// each Seek lands on a key frame, the last one or, as the pages here have 2 to
// 3 frames, the one before if the last is on the page of the frame asked for.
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
		} else if last := i / 16 * 16; !got.Key || j != last && (j != last-16 || i-last > 2) {
			t.Fatalf("Seek to frame %d: at frame %d, key %v", i, j, got.Key)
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

// TestLastPageFull: a packet that is cut short is on the page marked as the
// last one, also when it fills the page, so that its length is not lost.
func TestLastPageFull(t *testing.T) {
	for _, size := range []int{1, 400, 1200, 1600, 4096} {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.PageSize = size
		if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312}); err != nil {
			t.Fatal(err)
		}
		pkt := append([]byte{0xf8}, make([]byte, 399)...)
		for i := range int64(4) {
			before := buf.Len()
			p := media.Packet{Track: 1, PTS: i * 960, Data: pkt}
			if i == 3 {
				p.Duration = 100
			}
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
			if size == 1 && i < 3 && buf.Len() == before {
				t.Errorf("packet %d waits", i)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		for i, p := range drain(t, fresh(t, buf.Bytes())) {
			if p.PTS != int64(i)*960 || i == 3 && p.Duration != 100 {
				t.Errorf("page size %d: packet %d at %d for %d", size, i, p.PTS, p.Duration)
			}
		}
	}
}

// TestSeekVorbis: packets have the same times after a Seek as before, also
// when each goes over the border of a page.
func TestSeekVorbis(t *testing.T) {
	src := open(t, "sine.ogg")
	tr, in := src.Tracks()[0], drain(t, src)
	for _, size := range []int{1, 300, 4096} {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		w.PageSize = size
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
		r := fresh(t, buf.Bytes())
		all := drain(t, r)
		if len(all) != len(in) {
			t.Fatalf("page size %d: %d packets, want %d", size, len(all), len(in))
		}
		for i := range all {
			if all[i].PTS != in[i].PTS || all[i].Duration != in[i].Duration {
				t.Fatalf("page size %d: packet %d at %d for %d, want %d for %d", size, i, all[i].PTS, all[i].Duration, in[i].PTS, in[i].Duration)
			}
		}
		for i := range all {
			if err := r.Seek(1, media.ToDuration(all[i].PTS, tr.Timescale)); err != nil {
				t.Fatal(err)
			}
			got := drain(t, r)
			want := all[len(all)-len(got):]
			for j, p := range got {
				if p.PTS != want[j].PTS || p.Duration != want[j].Duration {
					t.Fatalf("page size %d: after Seek to packet %d, packet %d at %d for %d, want %d for %d", size, i, len(all)-len(got)+j, p.PTS, p.Duration, want[j].PTS, want[j].Duration)
				}
			}
		}
	}
}

// TestSeekVorbisLongPackets has pages that hold only a piece of a packet, and
// a last page whose time is cut. After a Seek to any place all times are those
// of a read from the start, and the first packet is the one that Seek says.
func TestSeekVorbisLongPackets(t *testing.T) {
	src := open(t, "sine.ogg")
	tr, in := src.Tracks()[0], drain(t, src)
	headers, err := XiphUnlace(tr.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	const cut = 100 // of the last packet
	for _, size := range []int{1, 2, 3, 255} {
		var buf bytes.Buffer
		w := NewPageWriter(&buf)
		seq := uint32(0)
		packet := func(data []byte, end int64, flags uint8) {
			segs := append(bytes.Repeat([]byte{255}, len(data)/255), byte(len(data)%255))
			for first := true; len(segs) > 0; first = false {
				pg := &Page{Serial: 1, Sequence: seq, Granule: -1, Segments: segs[:min(size, len(segs))]}
				n := min(255*size, len(data))
				pg.Data, data, segs = data[:n], data[n:], segs[len(pg.Segments):]
				pg.Flags = flags & FlagBOS
				if !first {
					pg.Flags |= FlagContinued
				}
				if len(segs) == 0 {
					pg.Granule = end
					pg.Flags |= flags
				}
				if err := w.WritePage(pg); err != nil {
					t.Fatal(err)
				}
				seq++
			}
		}
		for i, h := range headers {
			packet(h, 0, []uint8{FlagBOS, 0, 0}[i])
		}
		for i, p := range in[:len(in)-1] {
			end := p.PTS + p.Duration
			data := append(p.Data[:len(p.Data):len(p.Data)], make([]byte, 700)...)
			if i == len(in)-2 {
				packet(data, end-cut, FlagEOS)
			} else {
				packet(data, end, 0)
			}
		}
		r := fresh(t, buf.Bytes())
		all := drain(t, r)
		if n := len(all); n != len(in)-1 || all[n-1].Duration != in[n-1].Duration-cut {
			t.Fatalf("page size %d: %d packets, want %d", size, n, len(in)-1)
		}
		for i := range all {
			at := media.ToDuration(all[i].PTS+1, tr.Timescale) // rounded down
			if err := r.Seek(1, at); err != nil {
				t.Fatal(err)
			}
			got := drain(t, r)
			from := len(all) - len(got)
			for j, p := range got {
				if w := all[from+j]; p.PTS != w.PTS || p.Duration != w.Duration {
					t.Fatalf("page size %d: after Seek to packet %d, packet %d at %d for %d, want %d for %d", size, i, from+j, p.PTS, p.Duration, w.PTS, w.Duration)
				}
			}
			if from != max(i, 1) { // the very first one ends at 0, not after it
				t.Fatalf("page size %d: Seek to packet %d goes to %d", size, i, from)
			}
		}
	}
}

// TestLateStream: a stream that begins while another one goes on, which the
// format does not allow, does not keep Seek from the pages after it.
func TestLateStream(t *testing.T) {
	const n = 3000
	a, b := opusFile(t, n, 1), opusFile(t, 100, 2)
	cut := 0
	pr := NewPageReader(bytes.NewReader(a))
	for range 40 {
		pg, err := pr.ReadPage()
		if err != nil {
			t.Fatal(err)
		}
		cut = int(pg.Pos)
	}
	r := fresh(t, bytes.Join([][]byte{a[:cut], b, a[cut:]}, nil))
	drain(t, r)
	for i := 0; i < n; i += 111 {
		if err := r.Seek(1, time.Duration(i)*20*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		p := first(t, r)
		if j := int(p.Data[1]) | int(p.Data[2])<<8; p.Track != 1 || j > i || j < i-15 {
			t.Errorf("Seek to packet %d goes to %d of track %d", i, j, p.Track)
		}
	}
}

// TestShortTrack: a track of one page that ends early has the same times
// after a Seek of another track, and granule positions out of all measure
// do not turn into times of the other sign.
func TestShortTrack(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageDuration = 0.5
	for range 2 {
		if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 1, CodecDelay: 312}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range int64(100) {
		p := media.Packet{Track: 1, PTS: i * 960, Data: []byte{0xf8, byte(i), 0}}
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
		if p.Track = 2; i < 4 {
			if i == 3 {
				p.Duration = 100
			}
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := fresh(t, buf.Bytes())
	drain(t, r)
	if err := r.Seek(1, time.Second); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range drain(t, r) {
		if p.PTS != int64(p.Data[1])*960 {
			t.Errorf("packet %d of track %d at %d", p.Data[1], p.Track, p.PTS)
		}
		if p.Track == 2 {
			n++
		}
	}
	if n != 4 {
		t.Errorf("%d packets of the short track", n)
	}
	f := opusFile(t, 20, 0)
	for _, cut := range []int64{math.MaxInt64, math.MaxInt64 - 1e6, math.MinInt64 + 1e6} {
		r := fresh(t, shift(t, f, cut))
		if d := r.Tracks()[0].Duration; d < 0 || cut > 0 && d != 0 {
			t.Errorf("cut %d: Duration %d", cut, d)
		}
		for _, p := range drain(t, r) {
			if (p.PTS < 0) != (cut > 0) {
				t.Fatalf("cut %d: PTS %d", cut, p.PTS)
			}
		}
	}
}

// TestHeadless: a stream whose first page is damaged is left out, and counted.
func TestHeadless(t *testing.T) {
	a := opusFile(t, 100, 1)
	bad := opusFile(t, 100, 2)
	bad[30] ^= 1
	r := fresh(t, slices.Concat(a, bad, opusFile(t, 100, 3)))
	if n := r.Headless(); n != 0 {
		t.Errorf("%d at the start", n)
	}
	if n := len(drain(t, r)); n != 200 || r.Headless() != 1 {
		t.Errorf("%d packets, %d streams left out", n, r.Headless())
	}
}
