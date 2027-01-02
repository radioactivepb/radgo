package speex_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/media/speex"
)

// The test files: speexenc made them from 2.5 s of sound.
var files = []struct {
	name     string
	rate     int
	channels int
}{
	{"nb", 8000, 1},
	{"wb", 16000, 2},
	{"uwb", 32000, 1},
}

func load(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(t testing.TB, file []byte) *speex.Reader {
	t.Helper()
	r, err := speex.NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// readAll returns everything r gives, and how often it reported damage.
func readAll(t testing.TB, r audio.Source) (all []float32, damaged int) {
	t.Helper()
	buf := make([]float32, 1000)
	for {
		n, err := r.ReadFloat32(buf)
		all = append(all, buf[:n]...)
		switch {
		case err == io.EOF:
			return all, damaged
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err != nil:
			t.Fatal(err)
		}
	}
}

// TestDecode compares with every 7th sample of what speexdec gives, which is
// in 16 bit and clipped.
func TestDecode(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			r := open(t, load(t, f.name+".spx"))
			if got := r.Format(); got.SampleRate != f.rate || got.Channels != f.channels || !got.Float {
				t.Fatalf("format %+v", got)
			}
			got, damaged := readAll(t, r)
			length := int64(f.rate) * 5 / 2
			if r.Length() != length || int64(len(got)) != length*int64(f.channels) || damaged != 0 {
				t.Fatalf("length %d, got %d frames, damaged %d times; want %d", r.Length(), len(got)/f.channels, damaged, length)
			}
			ref := strings.Fields(string(load(t, f.name+".ref")))
			if len(ref) != (len(got)+6)/7 {
				t.Fatalf("%d reference samples for %d", len(ref), len(got))
			}
			loud := 0.0
			for i, s := range ref {
				want, err := strconv.Atoi(s)
				if err != nil {
					t.Fatal(err)
				}
				have := 32768 * float64(max(-1, min(1, got[7*i])))
				// Stereo makes two channels of one that was rounded to 16 bit.
				if math.Abs(have-float64(want)) > 2.5 {
					t.Fatalf("sample %d is %.1f, speexdec gives %d", 7*i, have, want)
				}
				loud = max(loud, math.Abs(have))
			}
			if loud < 8000 {
				t.Fatalf("the loudest sample is %.0f", loud)
			}
		})
	}
}

func TestNoEnhancement(t *testing.T) {
	file := load(t, "nb.spx")
	plain, err := speex.NewReader(bytes.NewReader(file), &speex.Options{NoEnhancement: true})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := readAll(t, open(t, file))
	b, _ := readAll(t, plain)
	if len(a) != len(b) || equal(a, b) {
		t.Fatalf("%d and %d samples, equal %v", len(a), len(b), equal(a, b))
	}
}

func equal(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSeek(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			r := open(t, load(t, f.name+".spx"))
			all, _ := readAll(t, r)
			length, ch := len(all)/f.channels, f.channels
			buf := make([]float32, 400*ch)
			for _, at := range []int{length / 2, 1, 0, length - 50, f.rate + 7} {
				if err := r.SeekFrame(int64(at)); err != nil {
					t.Fatal(err)
				}
				var got []float32
				for len(got) < len(buf) {
					n, err := r.ReadFloat32(buf[:len(buf)-len(got)])
					got = append(got, buf[:n]...)
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if want := min(length-at, 400); len(got) != want*ch {
					t.Fatalf("at %d: %d frames, want %d", at, len(got)/ch, want)
				}
				// The decoder has heard enough before to be nearly right.
				var diff float64
				for i, v := range got {
					diff = max(diff, math.Abs(float64(v-all[at*ch+i])))
				}
				if diff > 0.05 {
					t.Errorf("at %d: off by up to %.3f", at, diff)
				}
			}
			for _, past := range []int64{int64(length), 1 << 50} {
				if err := r.SeekFrame(past); err != nil {
					t.Fatal(err)
				}
				if n, err := r.ReadFloat32(buf); n != 0 || err != io.EOF {
					t.Fatalf("at %d: %d, %v", past, n, err)
				}
			}
			if err := r.SeekFrame(-1); err == nil {
				t.Error("a negative frame")
			}
		})
	}
}

// TestNotSeekable reads a stream: it plays, and cannot seek.
func TestNotSeekable(t *testing.T) {
	r, err := speex.NewReader(struct{ io.Reader }{bytes.NewReader(load(t, "nb.spx"))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Fatalf("SeekFrame: %v", err)
	}
	// The length is at the end of the file.
	if got, _ := readAll(t, r); len(got) < 20000 || len(got) > 20000+200 {
		t.Fatalf("%d frames", len(got))
	}
}

// packets is a demuxer of packets in memory.
type packets struct {
	track media.Track
	list  []media.Packet
	next  int
}

func (p *packets) Tracks() []media.Track { return []media.Track{p.track} }

func (p *packets) ReadPacket() (media.Packet, error) {
	if p.next == len(p.list) {
		return media.Packet{}, io.EOF
	}
	p.next++
	return p.list[p.next-1], nil
}

func (p *packets) Close() error { return nil }

func demux(t testing.TB, name string) *packets {
	t.Helper()
	d, err := ogg.NewReader(bytes.NewReader(load(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	p := &packets{track: d.Tracks()[0]}
	for {
		pk, err := d.ReadPacket()
		if err == io.EOF {
			return p
		}
		if err != nil {
			t.Fatal(err)
		}
		pk.Data = bytes.Clone(pk.Data)
		p.list = append(p.list, pk)
	}
}

// TestOggTimes looks at what media/ogg says of a Speex stream: times count
// decoded samples, of which the first ones are the delay of the codec.
func TestOggTimes(t *testing.T) {
	for _, c := range []struct {
		name          string
		delay, packet int64
	}{
		{"nb", 40 + 40, 160},
		{"wb", 143 + 80, 3 * 320},
		{"uwb", 349 + 160, 640},
	} {
		p := demux(t, c.name+".spx")
		tr := p.track
		if tr.Codec != "speex" || tr.Kind != media.KindAudio || len(tr.CodecPrivate) != 80 {
			t.Fatalf("%s: track %+v", c.name, tr)
		}
		if tr.CodecDelay != c.delay || !tr.ExactEnd || tr.Duration != tr.Timescale*5/2 || tr.Timescale != int64(tr.SampleRate) {
			t.Errorf("%s: delay %d, exact %v, duration %d/%d", c.name, tr.CodecDelay, tr.ExactEnd, tr.Duration, tr.Timescale)
		}
		for i, pk := range p.list {
			// The last packet says where the sound ends.
			if pk.PTS != int64(i)*c.packet || pk.Duration != c.packet && i != len(p.list)-1 {
				t.Fatalf("%s: packet %d at %d for %d", c.name, i, pk.PTS, pk.Duration)
			}
		}
	}
}

// TestOggSeek checks the times of the packets after a Seek of media/ogg.
func TestOggSeek(t *testing.T) {
	d, err := ogg.NewReader(bytes.NewReader(load(t, "nb.spx")))
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{2 * time.Second, time.Second, 0} {
		if err := d.Seek(0, at); err != nil {
			t.Fatal(err)
		}
		pk, err := d.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if want := int64(at / (time.Second / 8000)); pk.PTS > want || pk.PTS%160 != 0 {
			t.Errorf("at %v: the packet at %d", at, pk.PTS)
		}
	}
}

// TestFLV is a track without a header: wideband, as many frames in a packet
// as there are.
func TestFLV(t *testing.T) {
	// Wideband packets of Ogg, without the header that says so.
	p := demux(t, "wb.spx")
	p.track.CodecPrivate, p.track.CodecDelay, p.track.Duration, p.track.ExactEnd = nil, 0, 0, false
	for i := range p.list {
		p.list[i].Duration = 0
	}
	r, err := speex.NewTrackReader(p, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := r.Format(); f.SampleRate != 16000 || f.Channels != 1 {
		t.Fatalf("format %+v", f)
	}
	got, damaged := readAll(t, r)
	if want := len(p.list) * 3 * 320; len(got) != want || damaged != 0 {
		t.Fatalf("%d samples, damaged %d times, want %d", len(got), damaged, want)
	}
}

// TestDamage breaks a packet and loses one.
func TestDamage(t *testing.T) {
	whole, _ := readAll(t, open(t, load(t, "nb.spx")))
	for name, harm := range map[string]func(p *packets){
		// A wideband layer of no known mode.
		"broken": func(p *packets) { p.list[60].Data = []byte{0xf0, 0, 0} },
		"empty":  func(p *packets) { p.list[60].Data = []byte{0x7f} },
		"lost":   func(p *packets) { p.list = append(p.list[:60], p.list[61:]...) },
	} {
		p := demux(t, "nb.spx")
		harm(p)
		r, err := speex.NewTrackReader(p, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, damaged := readAll(t, r)
		if len(got) != len(whole) || damaged != 1 {
			t.Errorf("%s: %d samples, damaged %d times, want %d and 1", name, len(got), damaged, len(whole))
			continue
		}
		// Packet 60 begins at 60*160, less the delay of 80.
		const from = 60*160 - 80
		if !equal(got[:from], whole[:from]) || !equal(got[from:from+160], make([]float32, 160)) {
			t.Errorf("%s: not silence in place of the packet", name)
		}
	}
}

// TestCut cuts the file in its last page and in the one before.
func TestCut(t *testing.T) {
	file := load(t, "nb.spx")
	for _, n := range []int{len(file) - 1, len(file) - 200} {
		got, _ := readAll(t, open(t, file[:n]))
		if len(got) == 0 || len(got) >= 20000 {
			t.Errorf("%d bytes: %d frames", n, len(got))
		}
	}
	if _, err := speex.NewReader(bytes.NewReader(file[:len(file)/2]), nil); !errors.Is(err, speex.ErrFormat) {
		t.Errorf("half of the file: %v", err)
	}
}

// header returns nb.spx with a field of its header changed.
func header(t *testing.T, at int, v int32) []byte {
	t.Helper()
	file := bytes.Clone(load(t, "nb.spx"))
	// The first page: 28 bytes of page header, and the Speex header.
	const start = 28
	binary.LittleEndian.PutUint32(file[start+at:], uint32(v))
	page := file[:start+80]
	clear(page[22:26])
	binary.LittleEndian.PutUint32(page[22:], crc(page))
	return file
}

// crc is the checksum of an Ogg page.
func crc(p []byte) (c uint32) {
	for _, b := range p {
		c ^= uint32(b) << 24
		for range 8 {
			if c&(1<<31) != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
	}
	return c
}

func TestHeader(t *testing.T) {
	open(t, header(t, 48, 1)) // the helper makes a good page
	for name, c := range map[string]struct {
		at   int
		v    int32
		want error
	}{
		"bit stream": {44, 3, speex.ErrFormat}, // Ogg Speex of an old kind is passed over
		"mode":       {40, 3, speex.ErrFormat},
		"rate":       {36, 0, speex.ErrFormat},
		"frames":     {64, 100000, speex.ErrFormat},
	} {
		_, err := speex.NewReader(bytes.NewReader(header(t, c.at, c.v)), nil)
		if name == "bit stream" {
			if !errors.Is(err, speex.ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, bad := range []string{"", "OggS", "not Ogg at all"} {
		if _, err := speex.NewReader(strings.NewReader(bad), nil); !errors.Is(err, speex.ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
