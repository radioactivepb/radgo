package mp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// memFile is an io.WriteSeeker in memory.
type memFile struct {
	b   []byte
	pos int
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += int64(m.pos)
	case io.SeekEnd:
		off += int64(len(m.b))
	}
	m.pos = int(off)
	return off, nil
}

func (m *memFile) Write(p []byte) (int, error) {
	if n := m.pos + len(p); n > len(m.b) {
		m.b = append(m.b, make([]byte, n-len(m.b))...)
	}
	m.pos += copy(m.b[m.pos:], p)
	return len(p), nil
}

// container is a file format that can hold MP3.
type container struct {
	name string
	mux  func(io.WriteSeeker) media.Muxer
	open func(io.Reader) (media.Demuxer, error)
}

var containers = []container{
	{"matroska", func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }},
	{"mp4", func(w io.WriteSeeker) media.Muxer { return mp4.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return mp4.NewReader(r) }},
}

// file puts the frames of s in the container, first the frame head if it
// is not nil. The times begin at delay, and trim samples are hidden.
func (c *container) file(t testing.TB, s *synth, head []byte, delay, trim int64) []byte {
	t.Helper()
	b := s.encode()
	h := s.header()
	ch := 2
	if s.mono {
		ch = 1
	}
	out := &memFile{}
	m := c.mux(out)
	id, err := m.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecMP3, Timescale: int64(h.rate),
		SampleRate: h.rate, Channels: ch, CodecDelay: trim})
	if err != nil {
		t.Fatal(err)
	}
	var frames [][]byte
	if head != nil {
		frames = append(frames, head)
	}
	for i, at := range s.starts[:len(s.starts)-1] {
		frames = append(frames, b[at:s.starts[i+1]])
	}
	for _, f := range frames {
		if err := m.WritePacket(media.Packet{Track: id, PTS: delay, DTS: delay, Duration: int64(h.samples), Key: true, Data: f}); err != nil {
			t.Fatal(err)
		}
		delay += int64(h.samples)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	return out.b
}

func (c *container) reader(t testing.TB, in io.Reader) *Reader {
	t.Helper()
	d, err := c.open(in)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestContainers compares tracks with the same frames in a plain file.
func TestContainers(t *testing.T) {
	for i, c := range containers {
		for j, v := range []struct {
			version, rate int
			mono, free    bool
			kbit          int
			delay, trim   int64
		}{
			{1, 0, false, false, 0, 0, 0},
			{1, 2, true, false, 9, 0, 1105},
			{2, 0, false, false, 1, 0, 882},
			{3, 2, true, true, 0, 0, 3000},
			{1, 1, false, false, 0, 200000, 0},
			{1, 0, false, false, 9, 0, 1105}, // no whole number of ns
			{1, 0, false, false, 9, -100000, 0},
			{2, 0, false, false, 1, -30000, 882},
		} {
			frames := few(400)
			s := newSynth(uint64(800+10*i+j), v.version, v.rate, frames)
			s.mono, s.kbit = v.mono, v.kbit
			if v.free {
				s.free = 250
			}
			b := c.file(t, s, nil, v.delay, v.trim)
			plain, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
			r := c.reader(t, bytes.NewReader(b))
			ch := r.Format().Channels
			n := int64(len(plain)/ch) - v.trim
			want := plain[v.trim*int64(ch):]
			// Matroska counts in ms, and media/matroska rounds two times down.
			if d, ms := r.Length()-n, int64(r.Format().SampleRate/1000+1); (d < -2*ms || d > ms) && v.delay == 0 {
				t.Errorf("%s %d: length %d, want %d", c.name, j, r.Length(), n)
			}
			got, damaged := decodeAll(t, r)
			if damaged != 0 {
				t.Errorf("%s %d: %d errors", c.name, j, damaged)
			}
			same(t, c.name, got, want)
			for k := range few(60) {
				pos := s.rng.Int64N(n)
				if k < 5 {
					pos = []int64{0, 1, n - 1, n, n + 1}[k]
				}
				checkSeek(t, r, want, pos)
			}
			for _, pos := range []int64{n + 100000, 1 << 50, math.MaxInt64} {
				if err := r.SeekFrame(pos); err != nil {
					t.Fatal(err)
				}
				if n, err := r.ReadFloat32(make([]float32, 100)); n != 0 || err != io.EOF {
					t.Errorf("%s: position %d: %d, %v", c.name, pos, n, err)
				}
			}
			checkSeek(t, r, want, 0)

			// A stream: SeekFrame changes nothing.
			d, err := c.open(noSeek{bytes.NewReader(b)})
			if err != nil {
				continue // mp4 with the index at the end
			}
			if r, err = NewTrackReader(d, 0, nil); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
					t.Errorf("SeekFrame of a stream: %v", err)
				}
			}
			got, _ = decodeAll(t, r)
			same(t, c.name+", stream", got, want)
		}
	}
}

// TestTrackInfo has an Info frame in the first packet, which is not
// played. Its delay counts only if the container states none.
func TestTrackInfo(t *testing.T) {
	for _, trim := range []int64{0, 441} {
		s := newSynth(850, 1, 0, 60)
		b := containers[0].file(t, s, infoFrame(s, "Info", 60, 0, 576, 0), 0, trim)
		r := containers[0].reader(t, bytes.NewReader(b))
		want, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
		if trim == 0 {
			trim = 1105
		}
		want = want[2*trim:]
		got, damaged := decodeAll(t, r)
		if damaged != 0 {
			t.Errorf("%d errors", damaged)
		}
		same(t, "track", got, want)
		for _, pos := range []int64{0, 50, 20000, 60000} {
			checkSeek(t, r, want, pos)
		}
	}
}

// ending changes what a container says about the end.
type ending struct {
	media.Demuxer
	track media.Track
	last  int // packets before the one with padding
	pad   time.Duration
}

func (e *ending) Tracks() []media.Track { return []media.Track{e.track} }

func (e *ending) ReadPacket() (media.Packet, error) {
	p, err := e.Demuxer.ReadPacket()
	if e.last == 0 {
		p.Padding = e.pad
	}
	e.last--
	return p, err
}

func (e *ending) Seek(id int, at time.Duration) error {
	return e.Demuxer.(media.Seeker).Seek(id, at)
}

// TestTrackEnd has containers that say where the sound ends, by the length of
// the track or by the padding in the last packet.
func TestTrackEnd(t *testing.T) {
	const frames, trim, cut = 60, 1105, 700
	s := newSynth(860, 1, 0, frames)
	b := containers[1].file(t, s, nil, 0, trim)
	plain, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
	want := plain[2*trim : len(plain)-2*cut]
	rate := int64(s.header().rate)
	for _, exact := range []bool{true, false} {
		d, err := containers[1].open(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		e := &ending{Demuxer: d, track: d.Tracks()[0], last: -1}
		e.track.ExactEnd = exact
		if exact {
			e.track.Duration = int64(len(want) / 2)
		} else {
			e.last, e.pad = frames-1, media.ToDuration(cut, rate)
		}
		r, err := NewTrackReader(e, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, damaged := decodeAll(t, r)
		if damaged != 0 || len(got) != len(want) {
			t.Errorf("exact %v: %d errors, %d values, want %d", exact, damaged, len(got), len(want))
		}
		same(t, "track", got, want)
		if exact {
			for _, pos := range []int64{0, 5000, int64(len(got)/2) - 1, int64(len(got) / 2)} {
				checkSeek(t, r, got, pos)
			}
		}
	}
}

// TestLongDelay has tracks that hide more than they hold, by a delay that
// may not fit in 32 bits.
func TestLongDelay(t *testing.T) {
	s := newSynth(852, 1, 0, 100)
	check := func(name string, delay int64, r *Reader) {
		t.Helper()
		name = fmt.Sprintf("%s, delay %d", name, delay)
		want, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
		want = want[min(2*delay, int64(len(want))):]
		got, damaged := decodeAll(t, r)
		if damaged != 0 {
			t.Errorf("%s: %d errors", name, damaged)
		}
		same(t, name, got, want)
		for _, pos := range []int64{0, 100, 5000, 1 << 40} {
			checkSeek(t, r, want, pos)
		}
		if err := r.SeekFrame(math.MaxInt64); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, delay := range []int64{99 * 1152, 100 * 1152, 1 << 31, 1<<32 + 1105, 2999999999, 3e9, 1 << 40, math.MaxInt64 / 2} {
		p := &seekPackets{packets: *packetsOf(s)}
		p.all = p.list
		p.track.CodecDelay = delay
		if delay == math.MaxInt64/2 {
			p.track.CodecDelay = math.MaxInt64
		}
		r, err := NewTrackReader(p, 0, nil)
		if err != nil {
			t.Fatalf("delay %d: %v", delay, err)
		}
		check("packets", delay, r)
		if delay <= 1<<40 {
			b := containers[0].file(t, s, nil, 0, delay)
			check("matroska", delay, containers[0].reader(t, bytes.NewReader(b)))
		}
	}
}

// TestTrackLate opens a track whose demuxer has been read already.
func TestTrackLate(t *testing.T) {
	s := newSynth(855, 1, 0, 60)
	for _, c := range containers {
		b := c.file(t, s, nil, 0, 0)
		d, err := c.open(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		for range 20 {
			if _, err := d.ReadPacket(); err != nil {
				t.Fatal(err)
			}
		}
		r, err := NewTrackReader(d, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		want, damaged := decodeAll(t, r)
		if damaged != 0 || len(want) != 40*2*1152 {
			t.Errorf("%d errors, %d samples", damaged, len(want))
		}
		for _, pos := range []int64{0, 1000, 10000, 30000} {
			checkSeek(t, r, want, pos)
		}
	}
}

// packets is a Demuxer that cannot seek. A packet for track 0 stands for
// an error of the track in PTS.
type packets struct {
	track media.Track
	list  []media.Packet
	err   error
}

func (p *packets) Tracks() []media.Track { return []media.Track{p.track} }

func (p *packets) ReadPacket() (media.Packet, error) {
	if len(p.list) == 0 {
		if p.err != nil {
			return media.Packet{}, p.err
		}
		return media.Packet{}, io.EOF
	}
	x := p.list[0]
	p.list = p.list[1:]
	if x.Track == 0 {
		return media.Packet{}, &matroska.TrackError{Track: int(x.PTS), Err: matroska.ErrTooLarge}
	}
	return x, nil
}

// packetsOf returns the frames of s as packets, with times in samples.
func packetsOf(s *synth) *packets {
	b := s.encode()
	h := s.header()
	p := &packets{track: media.Track{ID: 1, Kind: media.KindAudio, Codec: media.CodecMP3, Timescale: int64(h.rate)}}
	for i, at := range s.starts[:len(s.starts)-1] {
		p.list = append(p.list, media.Packet{Track: 1, PTS: int64(i * h.samples), Key: true, Data: b[at:s.starts[i+1]]})
	}
	return p
}

// TestLostPackets checks that the time stays right when packets are gone.
func TestLostPackets(t *testing.T) {
	const size = 2 * 1152
	for _, c := range []struct {
		name string
		do   func(p *packets)
	}{
		{"three packets are gone", func(p *packets) { p.list = append(p.list[:10:10], p.list[13:]...) }},
		{"two packets cannot be read", func(p *packets) {
			p.list[10] = media.Packet{PTS: 1}
			p.list[11] = media.Packet{PTS: 1}
		}},
		{"a packet of another track cannot be read, and one of this", func(p *packets) {
			p.list[10] = media.Packet{PTS: 1}
			p.list = append(p.list, media.Packet{PTS: 2})
		}},
		{"garbage", func(p *packets) { p.list[10].Data = []byte("garbage") }},
		{"a free format frame without content", func(p *packets) { p.list[10].Data = []byte("\xff\xfb\x00\x00free") }},
		{"half a frame", func(p *packets) { p.list[10].Data = p.list[10].Data[:40] }},
	} {
		s := newSynth(860, 1, 0, 40)
		s.kbit = 9
		p := packetsOf(s)
		want, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
		c.do(p)
		r, err := NewTrackReader(p, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, damaged := decodeAll(t, r)
		if damaged != 1 || len(got) != len(want) {
			t.Fatalf("%s: %d errors, %d samples, want %d", c.name, damaged, len(got), len(want))
		}
		same(t, c.name, got[:10*size], want[:10*size])
		same(t, c.name, got[18*size:], want[18*size:])
	}

	// Two frames in one packet, and an empty one.
	s := newSynth(861, 1, 0, 40)
	p := packetsOf(s)
	want, _ := decodeAll(t, open(t, bytes.NewReader(s.out)))
	p.list[10].Data = append(bytes.Clone(p.list[10].Data), p.list[11].Data...)
	p.list[11].Data = nil
	r, err := NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, damaged := decodeAll(t, r)
	if damaged != 0 {
		t.Errorf("%d errors", damaged)
	}
	same(t, "two frames", got, want)

	// A jump that no sound can fill is ignored.
	p = packetsOf(s)
	for i := 20; i < 40; i++ {
		p.list[i].PTS += 1 << 60
	}
	if r, err = NewTrackReader(p, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = decodeAll(t, r); len(got) != len(want) {
		t.Errorf("a far jump: %d samples", len(got))
	}
}

func TestTrackErrors(t *testing.T) {
	s := newSynth(870, 1, 0, 10)
	bad := errors.New("bad sector")
	other := packetsOf(newSynth(1, 1, 1, 3)).list
	for _, c := range []struct {
		name string
		id   int
		do   func(p *packets)
		open error // from NewTrackReader
		read error // later
	}{
		{"no such track", 2, func(p *packets) {}, ErrFormat, nil},
		{"another codec", 0, func(p *packets) { p.track.Codec = media.CodecAAC }, ErrFormat, nil},
		{"no packets", 0, func(p *packets) { p.list = nil }, ErrFormat, nil},
		{"only garbage", 0, func(p *packets) {
			for i := range p.list {
				p.list[i].Data = []byte("garbage")
			}
		}, ErrFormat, nil},
		{"errors", 0, func(p *packets) { p.list = make([]media.Packet, 1000); p.track.ID = 0 }, ErrFormat, nil},
		{"Layer II of MPEG-2.5", 0, func(p *packets) { p.list[0].Data = append([]byte("\xff\xe5\x80\x00"), make([]byte, 835)...) }, ErrUnsupported, nil},
		{"input fails at once", 0, func(p *packets) { p.list, p.err = nil, bad }, bad, nil},
		{"input fails later", 0, func(p *packets) { p.err = bad }, nil, bad},
		{"the rate changes", 0, func(p *packets) { p.list = append(p.list, other...) }, nil, ErrUnsupported},
	} {
		p := packetsOf(s)
		c.do(p)
		r, err := NewTrackReader(p, c.id, nil)
		if !errors.Is(err, c.open) || err != nil && !strings.HasPrefix(err.Error(), "mp3: ") {
			t.Errorf("%s: %v, want %v", c.name, err, c.open)
		}
		if err != nil {
			continue
		}
		buf := make([]float32, 5000)
		for err == nil || errors.Is(err, audio.ErrDamaged) {
			_, err = r.ReadFloat32(buf)
		}
		if !errors.Is(err, c.read) || !strings.HasPrefix(err.Error(), "mp3: ") {
			t.Errorf("%s: read %v, want %v", c.name, err, c.read)
		}
	}
}

// badSeek fails after n reads.
type badSeek struct {
	io.ReadSeeker
	n int
}

func (b *badSeek) Read(p []byte) (int, error) {
	if b.n--; b.n < 0 {
		return 0, io.ErrClosedPipe
	}
	return b.ReadSeeker.Read(p)
}

// TestFailingSeek has an input that breaks in SeekFrame, and recovers.
func TestFailingSeek(t *testing.T) {
	s := newSynth(880, 1, 0, 400)
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	for i := range 2 {
		if i == 1 {
			b = containers[0].file(t, s, nil, 0, 0)
		}
		in := &badSeek{bytes.NewReader(b), 1 << 30}
		var r *Reader
		if i == 0 {
			r = open(t, in)
		} else {
			r = containers[0].reader(t, in)
			want, _ = decodeAll(t, open(t, bytes.NewReader(s.out)))
		}
		if _, err := r.ReadFloat32(make([]float32, 2)); err != nil {
			t.Fatal(err)
		}
		in.n = 1
		err := r.SeekFrame(400000)
		if !errors.Is(err, io.ErrClosedPipe) || errors.Is(err, audio.ErrNotSeekable) {
			t.Errorf("SeekFrame: %v", err)
		}
		if _, err := r.ReadFloat32(make([]float32, 1000)); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("read after a failed seek: %v", err)
		}
		in.n = 1 << 30
		checkSeek(t, r, want, 400000)
	}
}

func FuzzReader(f *testing.F) {
	for i := range 6 {
		s := newSynth(uint64(900+i), 1+i%3, i%2, 12)
		s.mono, s.crc = i == 3, i&1 == 1
		if i == 4 {
			s.free = 200
		}
		b := s.encode()
		if i > 1 {
			b = append(infoFrame(s, []string{"Xing", "VBRI"}[i&1], 12, len(b)+300, 576, 900), b...)
		}
		f.Add(b, int64(5000))
	}
	f.Add(append(id3(20, true), newSynth(910, 1, 0, 5).encode()...), int64(1))
	for _, b := range seeds12() {
		f.Add(b, int64(1500))
	}
	f.Fuzz(func(t *testing.T, b []byte, pos int64) {
		fuzzOne(t, b, pos)
	})
}

// FuzzDecode changes the content of the frames but not their headers, so
// that all of them are decoded.
func FuzzDecode(f *testing.F) {
	for i := range 6 {
		f.Add(uint64(i), uint8(i), make([]byte, 50), uint16(100))
	}
	f.Add(uint64(6), uint8(64), make([]byte, 50), uint16(100))
	f.Add(uint64(7), uint8(128+32), make([]byte, 50), uint16(100))
	f.Fuzz(func(t *testing.T, seed uint64, kind uint8, noise []byte, at uint16) {
		var b []byte
		var starts []int
		if layer := int(kind >> 6); layer == 1 || layer == 2 {
			s := newStream12(seed, layer, 1+int(kind%2), int(kind/3%3), 8)
			s.mono, s.crc, s.kbit = kind&32 != 0, kind&16 != 0, 8
			b, starts = s.encode(), s.starts
		} else {
			s := newSynth(seed, 1+int(kind%3), int(kind/3%3), 8)
			s.mono = kind&32 != 0
			b, starts = s.encode(), s.starts
		}
		for i, start := range starts[:8] {
			for j := start + headerSize; j < starts[i+1]; j++ {
				if k := j - headerSize - int(at)%len(b); k >= 0 && k < len(noise) {
					b[j] ^= noise[k]
				}
			}
		}
		fuzzOne(t, b, int64(seed%10000))
	})
}

func fuzzOne(t *testing.T, b []byte, pos int64) {
	r, err := NewReader(bytes.NewReader(b), nil)
	st, err2 := NewReader(noSeek{bytes.NewReader(b)}, nil)
	// Without the size of the file it does not show that a tag is too long
	// to be one.
	long := false
	for i := range b {
		long = long || tagSize(b[i:]) > int64(len(b)-i)
	}
	if !long && (err == nil) != (err2 == nil) {
		t.Fatalf("file: %v, stream: %v", err, err2)
	}
	if err != nil {
		return
	}
	x, damaged := decodeAll(t, r)
	if damaged > len(b)/20+2 || len(x) > 2*(100*len(b)+maxGap) {
		t.Fatalf("%d errors and %d samples from %d bytes", damaged, len(x), len(b))
	}
	for i, v := range x {
		if v != v || v > maxLevel || v < -maxLevel {
			t.Fatalf("sample %d is %v", i, v)
		}
	}
	if !long {
		y, _ := decodeAll(t, st)
		same(t, "stream", y, x)
	}
	total := int64(len(x) / r.f.Channels)
	if r.length < 0 && r.Length() != total {
		t.Fatalf("length %d, want %d", r.Length(), total)
	}
	fresh, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pos < 0 {
		pos = -(pos + 1)
	}
	for _, p := range []int64{pos % (total + 1), 0, total - 1} {
		for _, r := range []*Reader{r, fresh} {
			// A change of the format is an error after the last sample.
			if err := r.SeekFrame(max(p, 0)); err != nil && p < total {
				t.Fatal(err)
			} else if err == nil {
				checkSeek(t, r, x, max(p, 0))
			}
		}
	}
}

// seekPackets is packets with a Seek like that of the containers.
type seekPackets struct {
	packets
	all []media.Packet
}

func (p *seekPackets) Seek(_ int, t time.Duration) error {
	p.list = p.all
	for i, x := range p.all {
		if media.ToDuration(x.PTS, p.track.Timescale) <= t {
			p.list = p.all[i:]
		}
	}
	return nil
}

// FuzzTrack cuts a stream into packets of any size with any times.
func FuzzTrack(f *testing.F) {
	for i := range 4 {
		s := newSynth(uint64(920+i), 1+i%3, 0, 12)
		b := s.encode()
		var cuts []byte
		for j, at := range s.starts[:12] {
			n := s.starts[j+1] - at
			cuts = append(cuts, byte(n>>8), byte(n), 0, byte(j&1))
		}
		f.Add(b, cuts, int64(i*700), int64(5000))
	}
	for _, b := range seeds12() {
		f.Add(b, []byte{1, 0, 0, 0, 2, 0, 0, 1}, int64(481), int64(2000))
	}
	f.Fuzz(func(t *testing.T, b, cuts []byte, trim, pos int64) {
		p := &seekPackets{packets: packets{track: media.Track{ID: 1, Codec: media.CodecMP3, Timescale: 44100, CodecDelay: trim}}}
		for i, now := 0, int64(0); i+4 <= len(cuts) && len(b) > 0; i += 4 {
			n := min(int(binary.BigEndian.Uint16(cuts[i:])), len(b))
			p.all = append(p.all, media.Packet{Track: 1, PTS: now, Data: b[:n]})
			b = b[n:]
			now += 1152 + int64(int8(cuts[i+2]))<<8 + int64(int8(cuts[i+3]))
		}
		p.list = p.all
		r, err := NewTrackReader(p, 0, nil)
		if err != nil {
			return
		}
		pcm, _ := decodeAll(t, r)
		if most := 2 * 1152 * (len(b) + 200*len(cuts)); len(pcm) > most {
			t.Fatalf("%d samples", len(pcm))
		}
		for _, at := range []int64{pos, 0} {
			if err := r.SeekFrame(at); err == nil {
				decodeAll(t, r)
			}
		}
	})
}
