package opus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

func file(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(t testing.TB, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// readAll reads to the end and counts the errors for damage.
func readAll(t testing.TB, r *Reader) (pcm []float32, damaged int) {
	t.Helper()
	buf := make([]float32, 1000*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		pcm = append(pcm, buf[:n]...)
		switch {
		case err == io.EOF:
			return pcm, damaged
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err != nil:
			t.Fatal(err)
		}
	}
}

// packets returns the packets of an Ogg file, and its track.
func packets(t testing.TB, b []byte) (media.Track, []media.Packet) {
	t.Helper()
	d, err := ogg.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var all []media.Packet
	for {
		p, err := d.ReadPacket()
		if err != nil {
			return d.Tracks()[0], all
		}
		all = append(all, p)
	}
}

// demuxer gives packets from memory.
type demuxer struct {
	track   media.Track
	packets []media.Packet
}

func (d *demuxer) Tracks() []media.Track { return []media.Track{d.track} }

func (d *demuxer) ReadPacket() (media.Packet, error) {
	if len(d.packets) == 0 {
		return media.Packet{}, io.EOF
	}
	p := d.packets[0]
	d.packets = d.packets[1:]
	return p, nil
}

func TestReader(t *testing.T) {
	b := file(t, "a.opus")
	r := open(t, b)
	want := audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}
	if r.Format() != want {
		t.Errorf("Format is %+v", r.Format())
	}
	const frames = 57600 // 1.2 s
	if r.Length() != frames {
		t.Errorf("Length is %d, want %d", r.Length(), frames)
	}
	pcm, damaged := readAll(t, r)
	if len(pcm) != 2*frames || damaged != 0 {
		t.Errorf("%d samples and %d errors, want %d and none", len(pcm), damaged, 2*frames)
	}
	if _, err := r.ReadFloat32(make([]float32, 2)); err != io.EOF {
		t.Errorf("a read after the end gives %v", err)
	}

	// The same as the packets one by one.
	d, err := NewDecoder(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	tr, ps := packets(t, b)
	var all []float32
	buf := make([]float32, 2*MaxPacketSamples)
	for _, p := range ps {
		n, err := d.Decode(buf, p.Data)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, buf[:n]...)
	}
	for i, v := range all[2*tr.CodecDelay:][:len(pcm)] {
		if v != pcm[i] {
			t.Fatalf("sample %d is %v, and %v from Decoder", i, pcm[i], v)
		}
	}

	if _, err := r.ReadFloat32(make([]float32, 1)); err != io.ErrShortBuffer {
		t.Errorf("a read with too little room gives %v", err)
	}
}

func TestSeek(t *testing.T) {
	m, err := matroska.NewReader(bytes.NewReader(file(t, "a.webm")))
	if err != nil {
		t.Fatal(err)
	}
	webm, err := NewTrackReader(m, m.Tracks()[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := file(t, "a.opus")
	for name, r := range map[string]*Reader{
		"ogg":      open(t, a),
		"new":      open(t, a),
		"matroska": webm,
	} {
		var all []float32
		if name != "new" {
			all, _ = readAll(t, r)
		} else {
			all, _ = readAll(t, open(t, a))
		}
		frames := len(all) / 2
		rnd := rand.New(rand.NewPCG(1, 2))
		at := []int{0, 1, 311, 312, 313, 3839, 3840, 3841, 57599, frames - 1, frames, 57600, 57601, 0, frames + 1, math.MaxInt32}
		for range 20 {
			at = append(at, rnd.IntN(frames))
		}
		for _, f := range at {
			if err := r.SeekFrame(int64(f)); err != nil {
				t.Fatalf("%s: SeekFrame(%d): %v", name, f, err)
			}
			got, _ := readAll(t, r)
			want := all[2*min(f, frames):]
			if len(got) != len(want) {
				t.Errorf("%s: %d samples after SeekFrame(%d), want %d", name, len(got), f, len(want))
			} else if len(got) > 2000 && snr(want, got) < 30 {
				t.Errorf("%s: other samples after SeekFrame(%d): %.1f dB", name, f, snr(want, got))
			}
		}
	}
}

// TestSeekFar goes behind the end, also where the length is not known.
func TestSeekFar(t *testing.T) {
	tr, ps := packets(t, file(t, "a.opus"))
	tr.Duration = 0
	long := &seekDemuxer{demuxer{tr, ps}, ps}
	r, err := NewTrackReader(long, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []int64{57600, 1 << 40, math.MaxInt64} {
		for _, r := range []*Reader{r, open(t, file(t, "a.opus"))} {
			if err := r.SeekFrame(f); err != nil {
				t.Fatal(err)
			}
			if n, err := r.ReadFloat32(make([]float32, 10)); n != 0 || err != io.EOF {
				t.Errorf("SeekFrame(%d): %d samples and %v", f, n, err)
			}
		}
	}
}

// seekDemuxer is a demuxer that can seek.
type seekDemuxer struct {
	demuxer
	all []media.Packet
}

func (d *seekDemuxer) Seek(track int, at time.Duration) error {
	d.packets = d.all
	for len(d.packets) > 1 && media.ToDuration(d.packets[1].PTS, d.track.Timescale) <= at {
		d.packets = d.packets[1:]
	}
	return nil
}

func TestNotSeekable(t *testing.T) {
	b := file(t, "a.opus")
	want, _ := readAll(t, open(t, b))
	r, err := NewReader(io.MultiReader(bytes.NewReader(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Length() != -1 {
		t.Errorf("Length is %d", r.Length())
	}
	if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("SeekFrame gives %v", err)
	}
	buf := make([]float32, 5000)
	n, err := audio.ReadFull(r, buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("SeekFrame gives %v", err)
	}
	rest, _ := readAll(t, r)
	if got := append(buf[:n], rest...); !slices.Equal(got, want) {
		t.Error("SeekFrame changed the stream")
	}
}

// TestSurround checks the order of the channels: each one of the file has a
// sine wave of its own.
func TestSurround(t *testing.T) {
	r := open(t, file(t, "surround.opus"))
	if f := r.Format(); f.Channels != 6 || f.Layout != audio.Surround51 {
		t.Fatalf("Format is %+v", f)
	}
	pcm, _ := readAll(t, r)
	if len(pcm) != 6*19200 {
		t.Errorf("%d samples", len(pcm))
	}
	for ch := range 6 {
		best, top := 0, 0.0
		for k, hz := range []float64{1200, 1000, 800, 100, 600, 400} {
			var re, im float64
			for i := 2400; i < 16800; i++ {
				s, c := math.Sincos(2 * math.Pi * hz * float64(i) / 48000)
				re += c * float64(pcm[6*i+ch])
				im += s * float64(pcm[6*i+ch])
			}
			if p := re*re + im*im; p > top {
				best, top = k, p
			}
		}
		if best != ch {
			t.Errorf("channel %d has the sound of channel %d", ch, best)
		}
	}
}

func TestGain(t *testing.T) {
	b := file(t, "a.opus")
	tr, ps := packets(t, b)
	want, _ := readAll(t, open(t, b))
	tr.CodecPrivate = bytes.Clone(tr.CodecPrivate)
	binary.LittleEndian.PutUint16(tr.CodecPrivate[16:], uint16(0xffff&(-6*256)))
	for _, ignore := range []bool{false, true} {
		r, err := NewTrackReader(&demuxer{tr, ps}, tr.ID, &Options{IgnoreGain: ignore})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := readAll(t, r)
		g := 0.501187
		if ignore {
			g = 1
		}
		if len(got) != len(want) {
			t.Fatalf("%d samples, want %d", len(got), len(want))
		}
		for i, v := range got {
			if math.Abs(float64(v)-g*float64(want[i])) > 1e-5 {
				t.Fatalf("sample %d is %v, want %v times %v", i, v, g, want[i])
			}
		}
	}
}

// TestChain has streams one behind another, as broadcasts do.
func TestChain(t *testing.T) {
	a, s := file(t, "a.opus"), file(t, "surround.opus")
	one, _ := readAll(t, open(t, a))
	for _, seekable := range []bool{true, false} {
		for _, chained := range []bool{true, false} {
			var src io.Reader = bytes.NewReader(append(bytes.Clone(a), a...))
			if !seekable {
				src = io.MultiReader(src)
			}
			r, err := NewReader(src, &Options{Chained: chained})
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Concat(one, one)
			if !chained {
				want = one
			}
			if n := r.Length(); chained && n != -1 || !chained && seekable && n != int64(len(one)/2) {
				t.Errorf("Length is %d", n)
			}
			if got, _ := readAll(t, r); !slices.Equal(got, want) {
				t.Errorf("chained %v: %d samples from two streams, want %d", chained, len(got), len(want))
			}
			if !chained && seekable {
				if err := r.SeekFrame(1 << 40); err != nil {
					t.Fatal(err)
				}
				if got, _ := readAll(t, r); len(got) != 0 {
					t.Errorf("%d samples from behind the end", len(got))
				}
			}
		}
	}
	r, err := NewReader(bytes.NewReader(append(bytes.Clone(a), s...)), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]float32, 2*len(one))
	n, err := audio.ReadFull(r, got)
	if n != len(one) || !errors.Is(err, media.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a change of the channels gives %d samples and %v", n, err)
	}
	if err := r.SeekFrame(0); err != nil {
		t.Error(err)
	}
	if n, _ := audio.ReadFull(r, got[:100]); n != 100 {
		t.Error("SeekFrame does not go back after the change")
	}
}

// write makes an Ogg file of the packets, the times of which are shift
// samples later.
func write(t testing.TB, tr media.Track, ps []media.Packet, shift int64, duration float64) []byte {
	t.Helper()
	var b bytes.Buffer
	w := ogg.NewWriter(&b)
	w.PageDuration = duration
	id, err := w.AddTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		p.Track = id
		p.PTS += shift
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestChainSeek goes to and fro in a file of four streams. A seek that comes
// to a stream not read yet once gave it a wrong place.
func TestChainSeek(t *testing.T) {
	a := file(t, "a.opus")
	tr, ps := packets(t, a)
	short := write(t, tr, ps[:20], 0, 0.1)
	b := slices.Concat(a, short, a, short)
	read := func() *Reader {
		r, err := NewReader(bytes.NewReader(b), &Options{Chained: true})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	all, _ := readAll(t, read())
	frames := len(all) / 2
	if min := 2*57600 + 2*18000; frames < min {
		t.Fatalf("%d frames, want at least %d", frames, min)
	}
	rnd := rand.New(rand.NewPCG(5, 6))
	for range 6 {
		r := read()
		for range 8 {
			f := rnd.IntN(frames - 5000)
			if err := r.SeekFrame(int64(f)); err != nil {
				t.Fatal(err)
			}
			got := make([]float32, 9600)
			if n, err := audio.ReadFull(r, got); n != len(got) || snr(all[2*f:][:n], got) < 30 {
				t.Fatalf("other samples after SeekFrame(%d): %d of them, %v", f, n, err)
			}
		}
	}
}

// TestBroadcast has a recording that begins in the middle of a stream.
func TestBroadcast(t *testing.T) {
	tr, ps := packets(t, file(t, "a.opus"))
	r := open(t, write(t, tr, ps, 3600*48000, 1))
	n := r.Length()
	got, _ := readAll(t, r)
	if n != 57600 || int64(len(got)/2) != n || r.Length() != n {
		t.Errorf("Length is %d, then %d, and there are %d frames", n, r.Length(), len(got)/2)
	}
}

// TestCutFile has streams that begin before and after the time 0, as after a
// cut or beside a longer track.
func TestCutFile(t *testing.T) {
	tr, ps := packets(t, file(t, "a.opus"))
	for _, shift := range []int64{-9600, -240, 480, 96000} {
		r := open(t, write(t, tr, ps, shift, 1))
		n := r.Length()
		if got, _ := readAll(t, r); n != 57600 || int64(len(got)/2) != n {
			t.Errorf("Ogg, %d samples later: Length is %d, and there are %d frames", shift, n, len(got)/2)
		}

		f, err := os.Create(filepath.Join(t.TempDir(), "a.webm"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w := matroska.NewWriter(f) // it writes the duration if f can seek
		id, err := w.AddTrack(tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			p.Track = id
			p.PTS += shift
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		d, err := matroska.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		if r, err = NewTrackReader(d, 0, nil); err != nil {
			t.Fatal(err)
		}
		n = r.Length()
		if err := r.SeekFrame(0); err != nil || r.Length() != n {
			t.Errorf("Matroska, %d samples later: Length is %d, after a seek %d, %v", shift, n, r.Length(), err)
		}
		got, _ := readAll(t, r)
		// The times are in milliseconds there.
		if off := n - int64(len(got)/2); n < 57500 || off < -96 || off > 96 {
			t.Errorf("Matroska, %d samples later: Length is %d, and there are %d frames", shift, n, len(got)/2)
		}
	}
}

// TestLateTrack has containers whose duration does not count from 0, so that
// the first packet comes after the end that it gives.
func TestLateTrack(t *testing.T) {
	tr, ps := packets(t, file(t, "a.opus"))
	tr.Duration = 57600
	d := &demuxer{tr, ps}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ start, want int64 }{{0, 57600}, {9600, 48000}, {-9600, 67200}, {57600, 57600}, {1 << 40, 57600}} {
		r.t.late, r.t.length, r.t.links[0].started = true, 57600, false
		r.t.take(&media.Packet{PTS: c.start})
		if r.t.length != c.want {
			t.Errorf("start %d: length %d, want %d", c.start, r.t.length, c.want)
		}
	}
}

// TestShortPackets has first packets that are shorter by the samples to be
// dropped, as GStreamer writes them to MP4 files: the times are those of the
// sound. The last packet is shorter by the padding.
func TestShortPackets(t *testing.T) {
	b := file(t, "a.opus")
	want, _ := readAll(t, open(t, b))
	for _, short := range []int64{312, 960, 2000, 4000} { // from the first packet, and from up to five
		tr, ps := packets(t, b)
		for i := range ps {
			end := max(ps[i].PTS+ps[i].Duration-short, 0)
			ps[i].PTS = max(ps[i].PTS-short, 0)
			ps[i].Duration = end - ps[i].PTS
		}
		for _, before := range []int{0, 1000, len(want)} {
			r, err := NewTrackReader(&seekDemuxer{demuxer{tr, ps}, ps}, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if before == len(want) {
				if got, damaged := readAll(t, r); !slices.Equal(got, want) || damaged != 0 {
					t.Errorf("%d: %d samples and %d errors, want %d", short, len(got), damaged, len(want))
				}
			} else if _, err := audio.ReadFull(r, make([]float32, before)); err != nil {
				t.Fatal(err)
			}
			for _, f := range []int{30000, 0, 100, 648, 1000, 3528, 3600, 5000, 9000, 50000, 1} {
				if err := r.SeekFrame(int64(f)); err != nil {
					t.Fatal(err)
				}
				if got, _ := readAll(t, r); len(got) != len(want)-2*f || snr(want[2*f:], got) < 40 {
					t.Errorf("%d: SeekFrame(%d) gives %d samples, want %d", short, f, len(got), len(want)-2*f)
				}
			}
		}
	}
}

// TestNotSeekableTrack has a container whose input cannot seek.
func TestNotSeekableTrack(t *testing.T) {
	b := file(t, "a.webm")
	m, err := matroska.NewReader(io.MultiReader(bytes.NewReader(b)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTrackReader(m, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(1000); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("SeekFrame gives %v", err)
	}
	if m, err = matroska.NewReader(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	all, err := NewTrackReader(m, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := readAll(t, all)
	if got, _ := readAll(t, r); !slices.Equal(got, want) {
		t.Error("SeekFrame changed the stream")
	}
}

// TestManyHeaders has a small file with 1000 streams, each of which says
// that it has 255 parts.
func TestManyHeaders(t *testing.T) {
	head := append([]byte("OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\xff\xff\x00"), 0)
	tr := media.Track{Kind: media.KindAudio, Codec: media.CodecOpus, SampleRate: 48000, Channels: 1, Timescale: 48000, CodecPrivate: head}
	packet := bytes.Repeat([]byte{0xf8, 0}, 254) // 20 ms without sound, 254 times
	packet = append(packet, 0xf8)
	var b []byte
	for range 1000 {
		b = append(b, write(t, tr, []media.Packet{{Data: packet, Duration: 960}}, 0, 1)...)
	}
	r, err := NewReader(bytes.NewReader(b), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, damaged := readAll(t, r)
	runtime.ReadMemStats(&after)
	if len(got) != 1000*960 || damaged != 0 {
		t.Errorf("%d samples and %d errors", len(got), damaged)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 50<<20 {
		t.Errorf("%d MB for a file of %d KB", n>>20, len(b)>>10)
	}
}

// endless is an Ogg stream whose comment header never ends.
type endless struct {
	buf  bytes.Buffer
	seq  uint32
	read int
}

func (e *endless) Read(p []byte) (int, error) {
	if e.buf.Len() == 0 {
		pg := &ogg.Page{Serial: 7, Sequence: e.seq}
		if e.seq == 0 {
			pg.Data = []byte("OpusHead\x01\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00")
			pg.Flags, pg.Segments = ogg.FlagBOS, []byte{byte(len(pg.Data))}
		} else {
			pg.Segments, pg.Data = bytes.Repeat([]byte{255}, 255), make([]byte, 255*255)
			if e.seq > 1 {
				pg.Flags = ogg.FlagContinued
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

func TestEndlessHeader(t *testing.T) {
	e := &endless{}
	if _, err := NewReader(e, nil); !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) || e.read > 33<<20 {
		t.Errorf("%v after %d bytes", err, e.read)
	}
	e = &endless{}
	r, err := NewReader(io.MultiReader(bytes.NewReader(file(t, "a.opus")), e), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	n, err := audio.ReadFull(r, make([]float32, 200000))
	if n != 2*57600 || !errors.Is(err, ErrTooLarge) || e.read > 33<<20 {
		t.Errorf("chained: %d samples, %v after %d bytes", n, err, e.read)
	}
}

// bitPackets returns the packets of a .bit file.
func bitPackets(raw []byte) (ps [][]byte) {
	for len(raw) >= 8 {
		n := binary.BigEndian.Uint32(raw)
		ps = append(ps, raw[8:8+n])
		raw = raw[8+n:]
	}
	return ps
}

// TestSoften compares with silk_bwexpander of appendix A.
func TestSoften(t *testing.T) {
	a := make([]int32, 16)
	for i := range a {
		a[i] = int32(16000 - 937*i)
		if i%2 == 1 {
			a[i] = -a[i]
		}
	}
	soften(a)
	want := []int32{15520, -14173, 12892, -11676, 10521, -9425, 8385, -7399, 6465, -5580, 4742, -3950, 3201, -2493, 1825, -1195}
	if !slices.Equal(a, want) {
		t.Errorf("got %v, want %v", a, want)
	}
}

// TestLost leaves out packets, or damages them.
func TestLost(t *testing.T) {
	b := file(t, "a.opus")
	want, _ := readAll(t, open(t, b))
	level := func(x []float32) float64 {
		sum := 0.0
		for _, v := range x {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(x)))
	}

	t.Run("page", func(t *testing.T) {
		// Pages of one packet each, and some of them gone.
		tr, ps := packets(t, b)
		var out bytes.Buffer
		w := ogg.NewWriter(&out)
		w.PageDuration = 0.001
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			p.Track = 1
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		pr := ogg.NewPageReader(bytes.NewReader(out.Bytes()))
		var left []byte
		last := int64(0)
		for k := 0; ; k++ {
			_, err := pr.ReadPage()
			if k != 12 && k != 20 && k != 21 {
				left = append(left, out.Bytes()[last:pr.Pos()]...)
			}
			last = pr.Pos()
			if err != nil {
				break
			}
		}
		got, damaged := readAll(t, open(t, left))
		if len(got) != len(want) || damaged != 2 {
			t.Fatalf("%d samples and %d errors, want %d and 2", len(got), damaged, len(want))
		}
		if q := snr(want, got); q < 3 {
			t.Errorf("too different: %.1f dB", q)
		}
	})

	t.Run("pause", func(t *testing.T) {
		// In other containers a gap is a pause of the encoder.
		tr, ps := packets(t, b)
		ps = append(ps[:10:10], ps[12:]...)
		r, err := NewTrackReader(&demuxer{tr, ps}, tr.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, damaged := readAll(t, r)
		if len(got) != len(want) || damaged != 0 {
			t.Fatalf("%d samples and %d errors, want %d and none", len(got), damaged, len(want))
		}
	})

	t.Run("damage", func(t *testing.T) {
		tr, ps := packets(t, b)
		ps[10].Data = []byte{0xff} // code 3 without the count
		r, err := NewTrackReader(&demuxer{tr, ps}, tr.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, damaged := readAll(t, r); len(got) != len(want) || damaged != 1 {
			t.Fatalf("%d samples and %d errors, want %d and 1", len(got), damaged, len(want))
		}
	})

	t.Run("after", func(t *testing.T) {
		// What follows a lost packet was 3 and 6 times louder than all sound
		// before it: in the first file by the limit for the gain, in the
		// second by a sharp filter.
		for _, f := range []struct {
			name       string
			lost, size int
		}{{"speech.bit", 11, 5760}, {"speech20.bit", 8, 960}} {
			d, _ := NewDecoder(1, nil)
			buf := make([]float32, MaxPacketSamples)
			loud := 0.0
			for k, p := range bitPackets(file(t, f.name)) {
				if k == f.lost {
					d.Conceal(buf[:f.size])
					continue
				}
				if n, err := d.Decode(buf, p); err != nil || n != f.size {
					t.Fatalf("%s: %d samples and %v", f.name, n, err)
				}
				for part := range slices.Chunk(buf[:f.size], 480) {
					if l := level(part); k < f.lost {
						loud = max(loud, l)
					} else if l > 1.5*loud {
						t.Errorf("%s, packet %d: the level is %.3f, before it was at most %.3f", f.name, k, l, loud)
					}
				}
			}
		}
	})

	t.Run("again", func(t *testing.T) {
		// Each loss leaves the energies wrong for a while. In short packets
		// they are still wrong at the next one, and it was 35 times too loud.
		var loud [2]float64
		for i := range loud {
			d, _ := NewDecoder(1, nil)
			buf := make([]float32, 120)
			for k, p := range bitPackets(file(t, "short.bit")) {
				if i == 1 && k%10 == 7 {
					d.Conceal(buf)
				} else if n, err := d.Decode(buf, p); err != nil || n != len(buf) {
					t.Fatalf("packet %d: %d samples and %v", k, n, err)
				}
				loud[i] = max(loud[i], level(buf))
			}
		}
		if loud[1] > 1.5*loud[0] {
			t.Errorf("the level is up to %.3f with losses and %.3f without", loud[1], loud[0])
		}
	})

	t.Run("reset", func(t *testing.T) {
		// Reset forgets the loss, too.
		p := bitPackets(file(t, "speech.bit"))[2]
		d, _ := NewDecoder(1, nil)
		first, second := make([]float32, MaxPacketSamples), make([]float32, MaxPacketSamples)
		for _, buf := range [][]float32{first, second} {
			if _, err := d.Decode(buf, p); err != nil {
				t.Fatal(err)
			}
			d.Conceal(make([]float32, 960))
			d.Reset()
		}
		if !slices.Equal(first, second) {
			t.Error("a packet gives something else after a loss and Reset")
		}
	})

	t.Run("fade", func(t *testing.T) {
		for _, name := range []string{"mono", "stereo"} {
			// Each packet is the last one once.
			ps := bitPackets(file(t, name+".bit"))
			d, _ := NewDecoder(2, nil)
			buf := make([]float32, 2*MaxPacketSamples)
			for last := 3; last < len(ps); last += 3 {
				d.Reset()
				loud := 0.0
				for _, p := range ps[max(0, last-5) : last+1] {
					n, err := d.Decode(buf, p)
					if err != nil {
						t.Fatal(err)
					}
					loud = max(loud, level(buf[:n]))
				}
				for k := range 100 {
					d.Conceal(buf[:2*960])
					if l := level(buf[:2*960]); l > 2.5*loud+0.001 || k > 95 && l > 0.01*loud+0.001 {
						t.Fatalf("%s: %d ms after packet %d the level is %.4f, before it was %.4f", name, 20*k, last, l, loud)
					}
				}
			}
		}
	})
}

func TestDecoder(t *testing.T) {
	if _, err := NewDecoder(3, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("3 channels give %v", err)
	}
	_, ps := packets(t, file(t, "a.opus"))
	d, _ := NewDecoder(1, nil)
	if _, err := d.Decode(make([]float32, 100), ps[0].Data); err != io.ErrShortBuffer {
		t.Errorf("a short buffer gives %v", err)
	}
	if _, err := d.Decode(make([]float32, 100), nil); !errors.Is(err, audio.ErrDamaged) {
		t.Errorf("an empty packet gives %v", err)
	}
	n, err := d.Decode(make([]float32, 960), ps[0].Data)
	if n != 960 || err != nil {
		t.Errorf("a packet gives %d samples and %v", n, err)
	}
	d.Conceal(nil)
	defer func() {
		if recover() == nil {
			t.Error("Conceal took 100 samples")
		}
	}()
	d.Conceal(make([]float32, 100))
}

func TestHead(t *testing.T) {
	head := func(channels, family int, rest ...byte) []byte {
		b := append([]byte("OpusHead\x01"), byte(channels), 0, 0, 0, 0, 0, 0, 0, 0, byte(family))
		return append(b, rest...)
	}
	for _, c := range []struct {
		name string
		b    []byte
		err  error
	}{
		{"mono", head(1, 0), nil},
		{"stereo", head(2, 0), nil},
		{"silent channel", head(3, 1, 1, 1, 0, 255, 1), nil},
		{"others", head(9, 255, 9, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8), nil},
		{"no channels", head(0, 0), ErrFormat},
		{"3 without a mapping", head(3, 0), ErrFormat},
		{"9 with a layout", head(9, 1, 9, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8), ErrFormat},
		{"short", head(3, 1, 1, 1, 0, 1), ErrFormat},
		{"no streams", head(1, 1, 0, 0, 255), ErrFormat},
		{"more stereo than all", head(1, 1, 1, 2, 0), ErrFormat},
		{"too many", head(1, 1, 200, 100, 0), ErrFormat},
		{"wrong channel", head(1, 1, 1, 0, 1), ErrFormat},
		{"matrix", head(4, 3, 4, 0), ErrUnsupported},
		{"version", append([]byte("OpusHead\x11"), make([]byte, 10)...), ErrUnsupported},
		{"nothing", nil, ErrFormat},
	} {
		_, err := parseHead(c.b)
		if c.err == nil && err != nil || !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want %v", c.name, err, c.err)
		}
	}
	for n, o := range orders {
		seen := 0
		for _, k := range o {
			seen |= 1 << k
		}
		if len(o) != n || seen != 1<<n-1 || layouts[n].Channels() != n {
			t.Errorf("the order of %d channels is wrong", n)
		}
	}
}

func TestNotOpus(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("Ogg"), []byte("OggS"), []byte("RIFF....WAVE"), file(t, "a.webm")} {
		if _, err := NewReader(bytes.NewReader(b), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%.10q gives %v", b, err)
		}
	}
	d := &demuxer{track: media.Track{ID: 1, Codec: media.CodecMP3}}
	for id := range 3 {
		if _, err := NewTrackReader(d, id, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("track %d gives %v", id, err)
		}
	}
}

func TestPacket(t *testing.T) {
	fill := func(n int) []byte { return make([]byte, n) }
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	for _, c := range []struct {
		name  string
		b     []byte
		sizes []int // nil: not valid
	}{
		{"empty", nil, nil},
		{"one", join([]byte{0}, fill(10)), []int{10}},
		{"none", []byte{0}, []int{0}},
		{"too long", join([]byte{0}, fill(1276)), nil},
		{"two the same", join([]byte{1}, fill(10)), []int{5, 5}},
		{"two odd", join([]byte{1}, fill(9)), nil},
		{"two", join([]byte{2, 3}, fill(10)), []int{3, 7}},
		{"two, long", join([]byte{2, 252, 1}, fill(300)), []int{256, 44}},
		{"two, cut off", join([]byte{2, 11}, fill(10)), nil},
		{"count 0", []byte{3, 0}, nil},
		{"no count", []byte{3}, nil},
		{"many", join([]byte{3, 3}, fill(9)), []int{3, 3, 3}},
		{"many uneven", join([]byte{3, 3}, fill(10)), nil},
		{"many of their own", join([]byte{3, 0x83, 1, 2}, fill(10)), []int{1, 2, 7}},
		{"padding", join([]byte{3, 0x41, 4}, fill(10)), []int{6}},
		{"long padding", join([]byte{3, 0x41, 255, 1}, fill(265)), []int{10}},
		{"too much padding", join([]byte{3, 0x41, 11}, fill(10)), nil},
		{"over 120 ms", join([]byte{3<<3 | 3, 3}, fill(9)), nil},
		{"120 ms", join([]byte{16<<3 | 3, 48}, fill(48)), slicesOf(48, 1)},
	} {
		var p packet
		_, ok := p.parse(c.b, false)
		if ok != (c.sizes != nil) {
			t.Errorf("%s: valid is %v", c.name, ok)
			continue
		}
		if !ok {
			continue
		}
		if p.n != len(c.sizes) {
			t.Errorf("%s: %d frames, want %d", c.name, p.n, len(c.sizes))
			continue
		}
		for i, n := range c.sizes {
			if len(p.frames[i]) != n {
				t.Errorf("%s: frame %d has %d bytes, want %d", c.name, i, len(p.frames[i]), n)
			}
		}
	}
	// Each form with its own length, and something behind it.
	for _, b := range [][]byte{
		join([]byte{0, 10}, fill(10)),
		join([]byte{1, 5}, fill(10)),
		join([]byte{2, 3, 7}, fill(10)),
		join([]byte{3, 0x82, 3, 7}, fill(10)),
		join([]byte{3, 0x42, 2, 5}, fill(12)),
	} {
		var p packet
		rest, ok := p.parse(append(b, 1, 2, 3), true)
		if !ok || !bytes.Equal(rest, []byte{1, 2, 3}) {
			t.Errorf("% x: rest % x, %v", b[:4], rest, ok)
		}
	}
}

func slicesOf(n, v int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = v
	}
	return s
}

// TestTransform compares with the sum that defines the transform.
func TestTransform(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	var tmp scratch
	for i := range transforms() {
		tr := &transforms()[i]
		src, got := make([]float32, 2*tr.n), make([]float32, tr.n)
		for k := range src {
			src[k] = rnd.Float32() - 0.5
		}
		tr.dct4(got, src, 2, &tmp)
		for m := 0; m < tr.n; m += 7 {
			want := 0.0
			for k := range tr.n {
				want += float64(src[2*k]) * math.Cos(math.Pi/float64(tr.n)*(float64(m)+0.5)*(float64(k)+0.5))
			}
			if math.Abs(want-float64(got[m])) > 1e-4 {
				t.Fatalf("%d values: number %d is %v, want %v", tr.n, m, got[m], want)
			}
		}
	}
}

func FuzzDecoder(f *testing.F) {
	for _, name := range []string{"mono", "stereo"} {
		f.Add(file(f, name+".bit")[:2000], true)
	}
	f.Fuzz(func(t *testing.T, b []byte, stereo bool) {
		channels := 1
		if stereo {
			channels = 2
		}
		d, _ := NewDecoder(channels, nil)
		buf := make([]float32, MaxPacketSamples*channels)
		for k := 0; len(b) >= 8 && k < 50; k++ {
			n := min(int(binary.BigEndian.Uint32(b)&0xfff), len(b)-8)
			m, err := d.Decode(buf, b[8:8+n])
			if err != nil {
				m = 960 * channels
				d.Conceal(buf[:m])
			}
			for i, v := range buf[:m] {
				if v != v || v > math.MaxFloat32 || v < -math.MaxFloat32 {
					t.Fatalf("packet %d: sample %d is %v", k, i, v)
				}
			}
			b = b[8+n:]
		}
	})
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"a.opus", "surround.opus"} {
		b := file(f, name)
		f.Add(b, int64(5000))
		f.Add(append(bytes.Clone(b[:3000]), b...), int64(0))
	}
	f.Fuzz(func(t *testing.T, b []byte, frame int64) {
		r, err := NewReader(bytes.NewReader(b), &Options{Chained: frame%2 == 0})
		if err != nil {
			return
		}
		buf := make([]float32, 4096)
		if len(buf) < r.Format().Channels {
			t.Fatal("too many channels")
		}
		for range 2 {
			total := 0
			for total < 1<<20 {
				n, err := r.ReadFloat32(buf)
				if err != nil && n != 0 {
					t.Fatalf("%d samples with the error %v", n, err)
				}
				if total += n + 1; err != nil && !errors.Is(err, audio.ErrDamaged) {
					break
				}
			}
			if err := r.SeekFrame(frame); err != nil {
				return
			}
		}
	})
}

// FuzzTrack has a container with any times.
func FuzzTrack(f *testing.F) {
	one := func(pts, dur uint64, data ...byte) []byte {
		b := binary.BigEndian.AppendUint64(nil, pts)
		b = binary.BigEndian.AppendUint64(b, dur)
		return append(append(b, byte(len(data))), data...)
	}
	_, ps := packets(f, file(f, "a.opus"))
	var b []byte
	for i, p := range ps[:5] {
		b = append(b, one(uint64(20*i), 20, p.Data[:min(len(p.Data), 255)]...)...)
	}
	f.Add(b, int64(1000), int64(100))
	f.Add(slices.Concat(one(0, 1<<62, 3), one(1<<63, 1<<63, 3), one(1<<63-1, 5, 3)), int64(1), int64(1<<62))
	f.Fuzz(func(t *testing.T, b []byte, scale, frame int64) {
		d := &demuxer{track: media.Track{
			ID: 1, Codec: media.CodecOpus, Timescale: scale, Duration: frame, CodecDelay: scale >> 32,
			CodecPrivate: []byte("OpusHead\x01\x02\x00\x01\x00\x00\x00\x00\x00\x00\x00"),
		}}
		for len(b) >= 17 {
			n := min(int(b[16]), len(b)-17)
			d.packets = append(d.packets, media.Packet{
				Track: 1, PTS: int64(binary.BigEndian.Uint64(b)), Duration: int64(binary.BigEndian.Uint64(b[8:])), Data: b[17 : 17+n],
			})
			b = b[17+n:]
		}
		r, err := NewTrackReader(d, 1, nil)
		if err != nil {
			return
		}
		most := (len(d.packets) + 1) * 2 * (maxGap + MaxPacketSamples)
		buf := make([]float32, 1<<13)
		for total := 0; ; {
			n, err := r.ReadFloat32(buf)
			if err != nil && !errors.Is(err, audio.ErrDamaged) {
				return
			}
			if total += n; total > most {
				t.Fatalf("%d samples from %d packets", total, len(d.packets))
			}
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"mono", "stereo"} {
		b.Run(name, func(b *testing.B) {
			raw := file(b, name+".bit")
			d, _ := NewDecoder(1+len(name)/6, nil)
			buf := make([]float32, 2*MaxPacketSamples)
			b.ReportAllocs()
			total := 0
			for b.Loop() {
				for p := raw; len(p) >= 8; {
					n := binary.BigEndian.Uint32(p)
					m, err := d.Decode(buf, p[8:8+n])
					if err != nil {
						b.Fatal(err)
					}
					total += m / (1 + len(name)/6)
					p = p[8+n:]
				}
			}
			b.ReportMetric(float64(total)/SampleRate/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}

// BenchmarkTransform times the inverse MDCT of CELT's four frame sizes,
// from 2.5 ms to 20 ms.
func BenchmarkTransform(b *testing.B) {
	var tmp scratch
	src, dst := make([]float32, 960), make([]float32, 960)
	for i := range src {
		src[i] = float32(i%17) - 8
	}
	for _, t := range transforms() {
		b.Run(fmt.Sprint(t.n), func(b *testing.B) {
			for b.Loop() {
				t.dct4(dst, src, 1, &tmp)
			}
		})
	}
}

// BenchmarkResampler times the conversion of 20 ms of SILK's three rates to
// 48 kHz.
func BenchmarkResampler(b *testing.B) {
	for _, khz := range []int{8, 12, 16} {
		b.Run(fmt.Sprintf("%dkHz", khz), func(b *testing.B) {
			var r resampler
			r.start(khz)
			src, dst := make([]int16, 20*khz), make([]float32, 960)
			for i := range src {
				src[i] = int16(i * 977)
			}
			for b.Loop() {
				r.run(dst, src, 1)
			}
		})
	}
}
