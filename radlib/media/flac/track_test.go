package flac

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/ogg"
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

// mux puts the frames of s in a container. delay moves them in time, in
// samples.
func mux(t testing.TB, m media.Muxer, s *synth, delay int64) {
	t.Helper()
	b := s.encode()
	id, err := m.AddTrack(media.Track{
		Kind: media.KindAudio, Codec: media.CodecFLAC, CodecPrivate: b[:s.audio], Timescale: int64(s.rate),
		SampleRate: s.rate, Channels: len(s.pcm), PCM: media.PCMFormat{BitsPerSample: s.bps},
	})
	if err != nil {
		t.Fatal(err)
	}
	pos := delay
	for i, at := range s.starts[:len(s.starts)-1] {
		f := b[at:s.starts[i+1]]
		h, _ := parseHeader(f)
		if err := m.WritePacket(media.Packet{Track: id, PTS: pos, DTS: pos, Duration: int64(h.block), Key: true, Data: f}); err != nil {
			t.Fatal(err)
		}
		pos += int64(h.block)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

func muxOgg(t testing.TB, s *synth) []byte {
	m := &memFile{}
	mux(t, ogg.NewWriter(m), s, 0)
	return m.b
}

// smallPages returns a Writer that puts few packets on a page.
func smallPages(w io.Writer) *ogg.Writer {
	o := ogg.NewWriter(w)
	o.PageDuration = 0.02
	return o
}

// TestContainers reads and seeks in the files of all three containers.
func TestContainers(t *testing.T) {
	const total = 40000
	for i, c := range []struct {
		name  string
		mux   func(w io.WriteSeeker) media.Muxer
		open  func(r io.Reader) (media.Demuxer, error)
		delay int64
	}{
		{"ogg", func(w io.WriteSeeker) media.Muxer { return ogg.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return ogg.NewReader(r) }, 0},
		{"matroska", func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }, 0},
		{"matroska, later", func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }, 100000},
		{"mp4", func(w io.WriteSeeker) media.Muxer { return mp4.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return mp4.NewReader(r) }, 0},
		// With packets from before 0, as in a file that was cut (#141).
		{"ogg, earlier", func(w io.WriteSeeker) media.Muxer { return smallPages(w) }, func(r io.Reader) (media.Demuxer, error) { return ogg.NewReader(r) }, -5000},
		{"matroska, earlier", func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }, -5000},
		{"matroska, before 0", func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }, -50000},
	} {
		for _, variable := range []bool{false, true} {
			t.Run(c.name, func(t *testing.T) {
				s := newSynth(uint64(70+i), 16, 2, total)
				s.block, s.variable = 576, variable
				m := &memFile{}
				mux(t, c.mux(m), s, c.delay)
				d, err := c.open(bytes.NewReader(m.b))
				if err != nil {
					t.Fatal(err)
				}
				r, err := NewTrackReader(d, 0, &Options{VerifyMD5: true})
				if err != nil {
					t.Fatal(err)
				}
				if r.Length() != total {
					t.Errorf("length %d", r.Length())
				}
				want := s.interleaved()
				check(t, r, want)
				buf := make([]int32, 2)
				for range 100 {
					pos := s.rng.Int64N(total)
					if err := r.SeekFrame(pos); err != nil {
						t.Fatal(err)
					}
					if _, err := r.ReadInt32(buf); err != nil || !slices.Equal(buf, want[2*pos:2*pos+2]) {
						t.Fatalf("position %d: %v, %v, want %v", pos, buf, err, want[2*pos:2*pos+2])
					}
				}
				if err := r.SeekFrame(total + 5); err != nil {
					t.Fatal(err)
				}
				if _, err := r.ReadInt32(buf); err != io.EOF {
					t.Errorf("past the end: %v", err)
				}
				if err := r.SeekFrame(0); err != nil {
					t.Fatal(err)
				}
				check(t, r, want)

				// A stream: SeekFrame changes nothing.
				if d, err = c.open(noSeek{bytes.NewReader(m.b)}); err != nil {
					return // mp4 with the index at the end
				}
				if r, err = NewTrackReader(d, 0, nil); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
						t.Errorf("SeekFrame of a stream: %v", err)
					}
				}
				check(t, r, want)
			})
		}
	}
}

func TestOgg(t *testing.T) {
	s := newSynth(80, 16, 2, 20000)
	s.noTotal = true
	b := append([]byte("before"), muxOgg(t, s)...)
	in := bytes.NewReader(b)
	in.Seek(6, io.SeekStart)
	r := open(t, in, nil)
	if r.Length() != 20000 { // from the last page
		t.Errorf("length %d", r.Length())
	}
	want := s.interleaved()
	check(t, r, want)
	buf := make([]int32, 2)
	for _, pos := range []int64{12345, 0, 19999, 1} {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadInt32(buf); err != nil || buf[1] != want[2*pos+1] {
			t.Errorf("position %d: %v, %v", pos, buf, err)
		}
	}
	r = open(t, noSeek{bytes.NewReader(b[6:])}, nil)
	if r.Length() != -1 {
		t.Errorf("length of a stream: %d", r.Length())
	}
	check(t, r, want)

	// A page that is lost leaves silence.
	b[len(b)/2] ^= 1
	r = open(t, bytes.NewReader(b[6:]), nil)
	got, errs := readAll(t, r.ReadInt32, 2)
	if errs != 1 || len(got) != len(want) {
		t.Fatalf("a lost page: %d errors, %d samples, want %d", errs, len(got), len(want))
	}
	silent := 0
	for i, v := range got {
		if v != want[i] {
			if silent++; v != 0 {
				t.Fatalf("sample %d = %d, want %d or 0", i, v, want[i])
			}
		}
	}
	if silent == 0 || silent > len(want)/4 {
		t.Errorf("%d silent samples", silent)
	}
}

func TestTrackErrors(t *testing.T) {
	var vorbis bytes.Buffer
	w := ogg.NewWriter(&vorbis)
	if _, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecOpus, Channels: 1, SampleRate: 48000,
		CodecPrivate: []byte("OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00")}); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if _, err := NewReader(&vorbis, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("Ogg without FLAC: %v", err)
	}
	s := newSynth(1, 16, 1, 1000)
	private := s.encode()[:s.audio]
	for _, c := range []struct {
		name  string
		id    int
		setup []byte
		ok    bool
	}{
		{"good", 3, private, true},
		{"first", 0, private, true},
		{"not marked as the last block", 3, private[:42], true},
		{"other track", 4, private, false},
		{"no magic", 3, private[4:], false},
		{"cut", 3, private[:20], false},
	} {
		d := &packets{track: media.Track{ID: 3, Codec: media.CodecFLAC, CodecPrivate: c.setup, Timescale: 1}}
		r, err := NewTrackReader(d, c.id, nil)
		if (err == nil) != c.ok || err != nil && !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", c.name, err)
		}
		if err == nil {
			if _, err := r.ReadInt32(make([]int32, 1)); err != io.EOF {
				t.Errorf("%s: %v", c.name, err)
			}
		}
	}
	// Packets that are no frames, packets of other tracks, and an error.
	b := s.encode()
	d := &packets{track: media.Track{ID: 3, Codec: media.CodecFLAC, CodecPrivate: private, Timescale: 1}, err: io.ErrClosedPipe}
	d.list = []media.Packet{
		{Track: 3},
		{Track: 3, Data: []byte("junk")},
		{Track: 2, Data: []byte("junk")},
		{PTS: 2}, // blocks that cannot be read, of another track and ours
		{PTS: 3},
		{Track: 3, Data: b[s.starts[0]:s.starts[1]]},
	}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]int32, 192)
	for range 3 {
		if _, err := r.ReadInt32(buf); !errors.Is(err, audio.ErrDamaged) {
			t.Errorf("junk: %v", err)
		}
	}
	if _, err := r.ReadInt32(buf); err != nil || !slices.Equal(buf, s.pcm[0][:192]) {
		t.Errorf("after junk: %v", err)
	}
	if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("seek: %v", err)
	}
	if _, err := r.ReadInt32(buf); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("failing container: %v", err)
	}
}

// TestChainedOgg has streams one after the other, as radio stations send
// them. The Reader ends with the first and does not go on reading.
func TestChainedOgg(t *testing.T) {
	a, b := newSynth(81, 16, 1, 3000), newSynth(82, 16, 1, 100000)
	first := muxOgg(t, a)
	in := &counter{b: append(bytes.Clone(first), muxOgg(t, b)...)}
	check(t, open(t, in, nil), a.pcm[0])
	if in.n > len(first)+128<<10 {
		t.Errorf("%d bytes read, the first stream has %d", in.n, len(first))
	}
	r := open(t, bytes.NewReader(in.b), nil)
	check(t, r, a.pcm[0])
	if err := r.SeekFrame(2000); err != nil {
		t.Fatal(err)
	}
	check(t, r, a.pcm[0][2000:])
}

// TestSeekShortOgg seeks in an Ogg file whose times end before its samples
// do, as ffmpeg writes it when it cuts a file without encoding it again:
// the granule positions count from the cut, but the frame that holds it is
// there from its start (#132).
func TestSeekShortOgg(t *testing.T) {
	const total = 20000
	s := newSynth(95, 16, 2, total)
	s.block = 4096
	o := &memFile{}
	mux(t, smallPages(o), s, 0)
	// From 4096 on whole packets are from before the start (#141).
	for _, cut := range []int64{3000, 4095, 4096, 4097, 5000, 9000, 19000} {
		seekShortOgg(t, s, o.b, total, cut)
	}
}

func seekShortOgg(t *testing.T, s *synth, b []byte, total, cut int64) {
	t.Helper()
	pr := ogg.NewPageReader(bytes.NewReader(b))
	m := &memFile{}
	pw := ogg.NewPageWriter(m)
	for {
		p, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Granule > 0 {
			p.Granule -= cut
		}
		if err := pw.WritePage(p); err != nil {
			t.Fatal(err)
		}
	}
	want := s.interleaved()
	for _, pos := range []int64{0, 1, total - cut - 1, total - cut, total - 1000, total - 1, total, total + 9} {
		r := open(t, bytes.NewReader(m.b), nil)
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if got, errs := readAll(t, r.ReadInt32, 2); errs != 0 || !slices.Equal(got, want[2*min(pos, total):]) {
			t.Errorf("cut %d, position %d: %d errors, %d samples", cut, pos, errs, len(got)/2)
		}
	}
}

// noNegative is a Seeker that refuses a time below 0.
type noNegative struct{ *matroska.Reader }

func (n noNegative) Seek(id int, at time.Duration) error {
	if at < 0 {
		return errors.New("a time below 0")
	}
	return n.Reader.Seek(id, at)
}

func TestSeekerRefusesNegative(t *testing.T) {
	const total = 40000
	s := newSynth(96, 16, 2, total)
	s.block = 576
	for _, delay := range []int64{0, -300} { // the first packet still holds time 0
		m := &memFile{}
		mux(t, matroska.NewWriter(m), s, delay)
		d, err := matroska.NewReader(bytes.NewReader(m.b))
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewTrackReader(noNegative{d}, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := s.interleaved()
		for _, pos := range []int64{0, 1, 5000, 0, total - 1} {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatalf("SeekFrame(%d): %v", pos, err)
			}
			if got, errs := readAll(t, r.ReadInt32, 2); errs != 0 || !slices.Equal(got, want[2*pos:]) {
				t.Errorf("position %d: %d errors, %d samples", pos, errs, len(got)/2)
			}
		}
	}
}

// countReader counts the bytes read from it.
type countReader struct {
	*bytes.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// TestSeekFarPastEnd: a seek past the end, however far, does not read the
// whole file to find that out.
func TestSeekFarPastEnd(t *testing.T) {
	const total = 3 << 20
	b := muxOgg(t, newSynth(96, 16, 2, total))
	for _, pos := range []int64{total, total + 1, 2 * total, 1 << 50, math.MaxInt64} {
		c := &countReader{Reader: bytes.NewReader(b)}
		r := open(t, c, nil)
		c.n = 0
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if n, err := r.ReadInt32(make([]int32, 2)); n != 0 || err != io.EOF {
			t.Errorf("position %d: read %d samples, %v; want the end", pos, n, err)
		}
		if c.n > len(b)/2 {
			t.Errorf("position %d: read %d of %d bytes", pos, c.n, len(b))
		}
	}
}

// endlessHeader is an Ogg FLAC stream with padding blocks for ever.
type endlessHeader struct {
	empty bool // with empty packets, not large ones
	buf   bytes.Buffer
	seq   uint32
	read  int
}

func (e *endlessHeader) Read(p []byte) (int, error) {
	if e.buf.Len() == 0 {
		pg := &ogg.Page{Serial: 1, Sequence: e.seq, Segments: bytes.Repeat([]byte{255}, 255)}
		if e.seq == 0 {
			info := newSynth(1, 16, 1, 10).encode()[:42]
			pg.Flags = ogg.FlagBOS
			pg.Data = append([]byte("\x7fFLAC\x01\x00\x00\x00"), info...)
			pg.Segments = []byte{byte(len(pg.Data))}
		} else {
			pg.Segments[254] = 254
			pg.Data = make([]byte, 255*255-1)
			pg.Data[0] = 1
			if e.empty {
				clear(pg.Segments)
				pg.Data = nil
			}
		}
		if err := ogg.NewPageWriter(&e.buf).WritePage(pg); err != nil {
			return 0, err
		}
		e.seq++
	}
	n, _ := e.buf.Read(p)
	e.read += n
	return n, nil
}

func TestEndlessOggHeader(t *testing.T) {
	e := &endlessHeader{}
	if _, err := NewReader(e, nil); !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("%v", err)
	}
	if e.seq < 100 || e.read > maxOggHeader+1<<20 {
		t.Errorf("%d bytes read", e.read)
	}

	e = &endlessHeader{empty: true}
	if _, err := NewReader(e, nil); !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("empty packets: %v", err)
	}
	if e.seq > maxOggHeader/pageCost+10 {
		t.Errorf("%d pages of empty packets read", e.seq)
	}

	// The header of the next stream of a chained file.
	s := newSynth(84, 16, 1, 3000)
	e = &endlessHeader{}
	r := open(t, io.MultiReader(bytes.NewReader(muxOgg(t, s)), e), nil)
	got, buf := 0, make([]int32, 1000)
	n, err := r.ReadInt32(buf)
	for ; err == nil; n, err = r.ReadInt32(buf) {
		got += n
	}
	if got != 3000 || !errors.Is(err, media.ErrTooLarge) || e.read > maxOggHeader+1<<20 {
		t.Errorf("chained: %d samples, %v, %d bytes read", got, err, e.read)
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

// TestFailingSeek has an input that breaks in the first SeekFrame.
func TestFailingSeek(t *testing.T) {
	s := newSynth(83, 16, 1, 50000)
	for _, b := range [][]byte{s.encode(), muxOgg(t, s)} {
		in := &badSeek{bytes.NewReader(b), 1 << 30}
		r := open(t, in, nil)
		if _, err := r.ReadInt32(make([]int32, 1)); err != nil {
			t.Fatal(err)
		}
		in.n = 1
		err := r.SeekFrame(40000)
		if !errors.Is(err, io.ErrClosedPipe) || errors.Is(err, audio.ErrNotSeekable) {
			t.Errorf("SeekFrame: %v", err)
		}
		if _, err := r.ReadInt32(make([]int32, 1000)); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("read after a failed seek: %v", err)
		}
		in.n = 1 << 30
		if err := r.SeekFrame(40000); err != nil {
			t.Fatal(err)
		}
		check(t, r, s.pcm[0][40000:])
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

// TestToolFiles checks files of the flac tool by their own MD5.
func TestToolFiles(t *testing.T) {
	for _, name := range []string{"testdata/tool.flac", "testdata/tool.oga"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		r := open(t, bytes.NewReader(b), &Options{VerifyMD5: true})
		if r.info.md5 == [16]byte{} || r.Length() != 4800 {
			t.Fatalf("%s: length %d", name, r.Length())
		}
		all, errs := readAll(t, r.ReadInt32, 2)
		if errs != 0 || len(all) != 9600 {
			t.Errorf("%s: %d errors, %d samples", name, errs, len(all))
		}
		if err := r.SeekFrame(3333); err != nil {
			t.Fatal(err)
		}
		if rest, _ := readAll(t, r.ReadInt32, 2); !slices.Equal(rest, all[6666:]) {
			t.Errorf("%s: wrong samples after a seek", name)
		}
	}
}

func FuzzReader(f *testing.F) {
	for i, bps := range []int{4, 12, 16, 24, 32} {
		s := newSynth(uint64(i), bps, 1+i%3, 600)
		s.variable, s.block = i%2 == 0, 100
		s.comments = []string{"WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x3"}
		s.table = []seekPoint{{0, 0}, {200, 300}}
		f.Add(s.encode(), int64(300))
		f.Add(muxOgg(f, s), int64(300))
	}
	f.Fuzz(func(t *testing.T, b []byte, pos int64) {
		fuzzOne(t, fixSums(bytes.Clone(b)), pos)
		fuzzOne(t, b, pos)
	})
}

// fixSums makes the checksums of a native stream right where a frame
// header can be recognized, so that changed frames are decoded.
func fixSums(b []byte) []byte {
	var at []int
	for i := 0; i+maxHeader < len(b); i++ {
		if b[i] == 0xff && b[i+1]&0xfe == 0xf8 && fixCRC8(b[i:i+maxHeader]) {
			at = append(at, i)
		}
	}
	at = append(at, len(b))
	for i := range at[1:] {
		if f := b[at[i]:at[i+1]]; len(f) > 2 {
			fixCRC16(f)
		}
	}
	return b
}

func fuzzOne(t *testing.T, b []byte, pos int64) {
	r, err := NewReader(bytes.NewReader(b), &Options{VerifyMD5: true})
	st, err2 := NewReader(noSeek{bytes.NewReader(b)}, nil)
	if (err == nil) != (err2 == nil) {
		t.Fatalf("file: %v, stream: %v", err, err2)
	}
	if err != nil {
		return
	}
	// A few bytes can make very many samples, so stop at some point.
	const most = 1 << 21
	read := func(r *Reader) (out []int32) {
		ch := r.Format().Channels
		buf := make([]int32, 1<<16)
		for errs := 0; len(out) < most; {
			n, err := r.ReadInt32(buf)
			if n%ch != 0 || (err != nil) != (n == 0) {
				t.Fatalf("%d samples, %v", n, err)
			}
			out = append(out, buf[:n]...)
			if err != nil {
				if !errors.Is(err, audio.ErrDamaged) {
					if _, again := r.ReadInt32(buf); again != err {
						t.Fatalf("%v, then %v", err, again)
					}
					return out
				}
				if errs++; errs > len(b)+2 {
					t.Fatal("damage without end")
				}
			}
		}
		return out
	}
	x, y := read(r), read(st)
	if !slices.Equal(x, y) {
		t.Fatalf("file %d samples, stream %d", len(x), len(y))
	}
	lim := int32(1<<(r.Format().BitsPerSample-1) - 1)
	for i, v := range x {
		if v > lim || v < -lim-1 {
			t.Fatalf("sample %d = %d in %d bits", i, v, r.Format().BitsPerSample)
		}
	}
	for _, p := range []int64{pos & (1<<20 - 1), 0} {
		if err := r.SeekFrame(p); err != nil {
			continue
		}
		if z := read(r); p == 0 && !slices.Equal(z, x) {
			t.Fatalf("after SeekFrame(0): %d samples, before %d", len(z), len(x))
		}
	}
}

func openMatroska(t *testing.T, b []byte) *Reader {
	t.Helper()
	d, err := matroska.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTrackReader(d, 0, &Options{VerifyMD5: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestCodecDelay reads tracks with hidden samples at the start, such as an
// MP4 file that was cut without encoding it again (#131).
func TestCodecDelay(t *testing.T) {
	const total = 5000
	for i, trim := range []int64{1, 575, 576, 577, 3000, total - 1, total, total + 700} {
		for _, wrongMin := range []bool{false, true} {
			s := newSynth(uint64(90+i), 16, 2, total)
			s.block = 576
			if wrongMin { // the numbers are understood only after two frames
				s.minmax = [2]int{100, 576}
			}
			m := &memFile{}
			mux(t, hidden{mp4.NewWriter(m), trim}, s, 0)
			d, err := mp4.NewReader(bytes.NewReader(m.b))
			if err != nil {
				t.Fatal(err)
			}
			if got := d.Tracks()[0].CodecDelay; got != trim {
				t.Fatalf("CodecDelay %d, want %d", got, trim)
			}
			for _, first := range []int64{-1, 0, 700, total} { // what is sought first
				d, _ := mp4.NewReader(bytes.NewReader(m.b))
				r, err := NewTrackReader(d, 0, &Options{VerifyMD5: true})
				if err != nil {
					t.Fatal(err)
				}
				n := max(total-trim, 0)
				if n > 0 && r.Length() != n {
					t.Errorf("trim %d: length %d", trim, r.Length())
				}
				want := s.interleaved()[2*(total-n):]
				if first < 0 {
					check(t, r, want)
				}
				for _, pos := range []int64{max(first, 0), 0, 1, 575, 576, 1500, n - 1, n, 1 << 62, 1<<63 - 1} {
					if pos < 0 {
						continue
					}
					if err := r.SeekFrame(pos); err != nil {
						t.Fatalf("trim %d: SeekFrame(%d): %v", trim, pos, err)
					}
					if got, errs := readAll(t, r.ReadInt32, 2); errs != 0 || !slices.Equal(got, want[2*min(pos, n):]) {
						t.Errorf("trim %d, position %d: %d errors, %d samples, want %d", trim, pos, errs, len(got)/2, n-min(pos, n))
					}
				}
			}
		}
	}
}

// hidden gives the track of a Muxer a CodecDelay.
type hidden struct {
	media.Muxer
	delay int64
}

func (h hidden) AddTrack(t media.Track) (int, error) {
	t.CodecDelay = h.delay
	return h.Muxer.AddTrack(t)
}

// holes moves the packets number 20 and 50 and those after them by skip each.
type holes struct {
	media.Muxer
	skip int64
	n    int
	at   [2]int64 // the times of the two in the sound
}

func (l *holes) WritePacket(p media.Packet) error {
	if l.n == 20 {
		l.at[0] = p.PTS
	}
	if l.n == 50 {
		l.at[1] = p.PTS
	}
	if l.n >= 20 {
		p.PTS += l.skip
	}
	if l.n >= 50 {
		p.PTS += l.skip
	}
	p.DTS = p.PTS
	l.n++
	return l.Muxer.WritePacket(p)
}

// TestHoles reads tracks from which sound was cut out before the encoder, so
// that only the times of the packets tell of it.
func TestHoles(t *testing.T) {
	const total, block, skip = 40000, 576, 30000
	for _, variable := range []bool{false, true} {
		s := newSynth(120, 16, 2, total)
		s.block, s.variable = block, variable
		all := s.interleaved()
		for _, name := range []string{"mp4", "matroska"} {
			m := &memFile{}
			h := &holes{Muxer: mp4.NewWriter(m), skip: skip}
			if name == "matroska" {
				h.Muxer = matroska.NewWriter(m)
			}
			mux(t, h, s, 0)
			first, second := int(h.at[0]), int(h.at[1])
			open := func() *Reader {
				if name == "matroska" {
					return openMatroska(t, m.b)
				}
				d, err := mp4.NewReader(bytes.NewReader(m.b))
				if err != nil {
					t.Fatal(err)
				}
				r, err := NewTrackReader(d, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			r := open()
			got, errs := readAll(t, r.ReadInt32, 2)
			tick := s.rate/1000 + 1 // Matroska counts in ms
			if name == "mp4" {
				tick = 0
			}
			if errs != 2 {
				t.Errorf("%s: %d errors", name, errs)
			}
			// Where the parts begin that were not cut.
			a := 2 * first
			b := a
			for b < len(got) && got[b] == 0 && got[b+1] == 0 {
				b += 2
			}
			n := (len(got) - 2*total) / 2
			if n < 2*skip-2*tick || n > 2*skip+2*tick || !slices.Equal(got[:a], all[:a]) || !slices.Equal(got[len(got)-2*(total-second):], all[2*second:]) {
				t.Fatalf("%s: %d frames of silence, want %d", name, n, 2*skip)
			}
			if x := (b - a) / 2; x < skip-tick || x > skip+tick+2 {
				t.Errorf("%s: the first hole has %d frames", name, x)
			}
			for _, read := range []bool{true, false} { // the holes are known, or not
				for range 40 {
					pos := s.rng.IntN(len(got) / 2)
					if !read {
						r = open()
					}
					if err := r.SeekFrame(int64(pos)); err != nil {
						t.Fatal(err)
					}
					x, _ := readAll(t, r.ReadInt32, 2)
					off := len(got)/2 - pos - len(x)/2
					if read && off != 0 || off < -tick || off > tick {
						t.Fatalf("%s, read %v: %d frames from %d, want %d", name, read, len(x)/2, pos, len(got)/2-pos)
					}
					end := min(len(x), 2*(total-second))
					if !slices.Equal(x[len(x)-end:], got[len(got)-end:]) || read && !slices.Equal(x, got[2*pos:]) {
						t.Fatalf("%s, read %v: other samples from %d", name, read, pos)
					}
				}
			}
		}
	}
}
