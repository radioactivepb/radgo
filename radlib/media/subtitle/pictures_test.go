package subtitle_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// What follows writes PGS as a disc has it, for the tests and for
// testdata/gen.sh.

func segment(typ byte, data ...byte) []byte {
	return append([]byte{typ, byte(len(data) >> 8), byte(len(data))}, data...)
}

func u16(v int) []byte { return []byte{byte(v >> 8), byte(v)} }

// shape returns the palette indices of a test picture: a frame of 1, filled
// with 2, with a hole.
func shape(w, h int) []byte {
	p := make([]byte, w*h)
	for y := range h {
		for x := range w {
			switch {
			case x < 3 || y < 3 || x >= w-3 || y >= h-3:
				p[y*w+x] = 1
			case x > w/3 && x < 2*w/3 && y > h/3 && y < 2*h/3:
				p[y*w+x] = 0
			default:
				p[y*w+x] = 2
			}
		}
	}
	return p
}

func pgsEncode(w int, pix []byte) []byte {
	var out []byte
	for ; len(pix) > 0; pix = pix[w:] {
		for x := 0; x < w; {
			c, n := pix[x], 1
			for x+n < w && pix[x+n] == c && n < 16383 {
				n++
			}
			x += n
			switch {
			case c != 0 && n < 3:
				for range n {
					out = append(out, c)
				}
			case c == 0 && n < 64:
				out = append(out, 0, byte(n))
			case c == 0:
				out = append(out, 0, 0x40|byte(n>>8), byte(n))
			case n < 64:
				out = append(out, 0, 0x80|byte(n), c)
			default:
				out = append(out, 0, 0xc0|byte(n>>8), byte(n), c)
			}
		}
		out = append(out, 0, 0)
	}
	return out
}

// pgsPalette: white, red and black at half strength.
var pgsColors = []byte{0, 0 /* id, version */, 1, 235, 128, 128, 255, 2, 81, 240, 90, 255, 3, 16, 128, 128, 128}

type show struct {
	id, x, y, w, h int
	forced         bool
}

// displaySet returns the segments of one composition. pieces cuts each
// object's data into that many segments.
func displaySet(width, height, pieces int, objects ...show) []byte {
	state := byte(0x80)
	if len(objects) == 0 {
		state = 0
	}
	c := append(append(u16(width), u16(height)...), 0x10, 0, 1, state, 0, 0, byte(len(objects)))
	for _, o := range objects {
		flags := byte(0)
		if o.forced {
			flags = 0x40
		}
		c = append(append(append(append(c, u16(o.id)...), 0, flags), u16(o.x)...), u16(o.y)...)
	}
	out := segment(0x16, c...)
	if len(objects) > 0 {
		out = append(out, segment(0x14, pgsColors...)...)
	}
	for _, o := range objects {
		rle := pgsEncode(o.w, shape(o.w, o.h))
		n := len(rle) + 4
		data := append([]byte{byte(n >> 16), byte(n >> 8), byte(n)}, append(u16(o.w), u16(o.h)...)...)
		data = append(data, rle...)
		size := len(data)/pieces + 1
		for i := 0; len(data) > 0; i++ {
			flags := byte(0)
			if i == 0 {
				flags |= 0x80
			}
			piece := data[:min(size, len(data))]
			data = data[len(piece):]
			if len(data) == 0 {
				flags |= 0x40
			}
			out = append(out, segment(0x15, append(append(u16(o.id), 0, flags), piece...)...)...)
		}
	}
	return append(out, segment(0x80)...)
}

var testShows = []struct {
	at      time.Duration
	objects []show
}{
	{1 * time.Second, []show{{id: 0, x: 40, y: 180, w: 100, h: 40}}},
	{2 * time.Second, nil},
	{3 * time.Second, []show{{id: 0, x: 40, y: 180, w: 100, h: 40}, {id: 1, x: 200, y: 20, w: 80, h: 30, forced: true}}},
	{4 * time.Second, nil},
}

// sup returns the test subtitles as a .sup file.
func sup() []byte {
	var out []byte
	for _, s := range testShows {
		set := displaySet(320, 240, 2, s.objects...)
		for len(set) > 0 {
			n := 3 + int(binary.BigEndian.Uint16(set[1:]))
			out = append(out, 'P', 'G')
			out = binary.BigEndian.AppendUint32(out, uint32(s.at*90000/time.Second))
			out = binary.BigEndian.AppendUint32(out, 0)
			out = append(out, set[:n]...)
			set = set[n:]
		}
	}
	return out
}

func TestWriteSUP(t *testing.T) {
	if name := os.Getenv("RADLIB_WRITE_SUP"); name != "" {
		if err := os.WriteFile(name, sup(), 0o666); err != nil {
			t.Fatal(err)
		}
	}
}

var (
	white  = color.NRGBA{255, 255, 255, 255}
	clear0 = color.NRGBA{}
)

// describe writes a Screen's pictures as "x,y wxh" with a * for a forced one,
// and checks the colors of the test shape.
func describe(t *testing.T, s subtitle.Screen) string {
	t.Helper()
	var out []string
	for _, p := range s.Pictures {
		b := p.Image.Bounds()
		d := fmt.Sprintf("%d,%d %dx%d", p.X, p.Y, b.Dx(), b.Dy())
		if p.Forced {
			d += "*"
		}
		out = append(out, d)
	}
	return strings.Join(out, " ")
}

// shaped checks that the picture at x, y of its image is the test shape.
func shaped(t *testing.T, p subtitle.Picture, x, y int) {
	t.Helper()
	if c := p.Image.NRGBAAt(x, y); c != white {
		t.Errorf("the frame is %v", c)
	}
	if c := p.Image.NRGBAAt(x+10, y+10); c.R < 250 || c.G > 5 || c.B > 5 || c.A != 255 {
		t.Errorf("the filling is %v", c)
	}
	if c := p.Image.NRGBAAt(x+50, y+20); c != clear0 {
		t.Errorf("the hole is %v", c)
	}
}

func screens(t *testing.T, name string) (media.Track, []subtitle.Screen) {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := demux.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := d.Tracks()[0]
	dec, err := subtitle.NewPictureDecoder(tr)
	if err != nil {
		t.Fatal(err)
	}
	var all []subtitle.Screen
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return tr, all
		}
		if err != nil {
			t.Fatal(err)
		}
		s, err := dec.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, s...)
	}
}

func TestPGSTracks(t *testing.T) {
	for _, name := range []string{"pgs.mkv", "pgs.m2ts"} {
		tr, all := screens(t, name)
		if tr.Codec != media.CodecPGS || tr.Kind != media.KindSubtitle {
			t.Fatalf("%s: %s %v", name, tr.Codec, tr.Kind)
		}
		want := []string{"40,180 100x40", "", "40,180 100x40 200,20 80x30*", ""}
		if len(all) != len(want) {
			t.Fatalf("%s: %d screens", name, len(all))
		}
		for i, s := range all {
			if got := describe(t, s); got != want[i] || s.Width != 320 || s.Height != 240 || s.End != 0 {
				t.Errorf("%s: screen %d: %q in %dx%d to %v, want %q", name, i, got, s.Width, s.Height, s.End, want[i])
			}
			if d := s.Start - all[0].Start - time.Duration(i)*time.Second; d < -time.Millisecond || d > time.Millisecond {
				t.Errorf("%s: screen %d at %v", name, i, s.Start)
			}
		}
		shaped(t, all[0].Pictures[0], 0, 0)
	}
}

func TestVobSubTracks(t *testing.T) {
	for _, name := range []string{"vob.mkv", "vob.mp4"} {
		tr, all := screens(t, name)
		if tr.Codec != media.CodecVobSub || tr.Kind != media.KindSubtitle {
			t.Fatalf("%s: %s %v", name, tr.Codec, tr.Kind)
		}
		// ffmpeg makes one picture of the two, which takes the forced mark.
		want := []string{"40,180 100x40", "40,20 240x200*"}
		if len(all) != len(want) {
			t.Fatalf("%s: %d screens", name, len(all))
		}
		for i, s := range all {
			if got := describe(t, s); got != want[i] || s.Width != 320 || s.Height != 240 || s.End <= s.Start {
				t.Errorf("%s: screen %d: %q in %dx%d from %v to %v, want %q", name, i, got, s.Width, s.Height, s.Start, s.End, want[i])
			}
		}
		shaped(t, all[0].Pictures[0], 0, 0)
		shaped(t, all[1].Pictures[0], 0, 160)
	}
}

func TestSUPReader(t *testing.T) {
	r := subtitle.NewSUPReader(bytes.NewReader(sup()))
	var got []string
	for {
		s, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%v-%v:%s", s.Start, s.End, describe(t, s)))
	}
	want := "1s-2s:40,180 100x40|2s-3s:|3s-4s:40,180 100x40 200,20 80x30*|4s-0s:"
	if strings.Join(got, "|") != want {
		t.Errorf("got %q", got)
	}
	data := sup()
	for _, bad := range [][]byte{[]byte("not a .sup file"), data[:len(data)-2], data[:40]} {
		r := subtitle.NewSUPReader(bytes.NewReader(bad))
		var err error
		for err == nil {
			_, err = r.Next()
		}
		if !errors.Is(err, subtitle.ErrFormat) {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
}

// vobFiles makes .idx and .sub files of the subpictures of vob.mkv: each cut
// into two packets of the private stream, with a packet of another language
// between them.
func vobFiles(t testing.TB) (idx string, sub []byte) {
	f, err := os.Open("testdata/vob.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := demux.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	idx = "# VobSub index file, v7\n" + string(d.Tracks()[0].CodecPrivate) + "\nid: en, index: 1\n"
	pack := []byte{0, 0, 1, 0xba, 0x44, 0, 4, 0, 4, 1, 1, 0x89, 0xc3, 0xf8}
	pes := func(stream byte, data []byte) {
		sub = append(sub, pack...)
		sub = append(sub, 0, 0, 1, 0xbd)
		sub = binary.BigEndian.AppendUint16(sub, uint16(4+len(data)))
		sub = append(sub, 0x81, 0, 0, stream)
		sub = append(sub, data...)
	}
	for i := 0; ; i++ {
		p, err := d.ReadPacket()
		if err != nil {
			return idx, sub
		}
		idx += fmt.Sprintf("timestamp: 00:00:%02d:000, filepos: %09x\n", 1+3*i, len(sub))
		half := len(p.Data) / 2
		pes(0x21, p.Data[:half])
		pes(0x20, []byte("another language"))
		pes(0x21, p.Data[half:])
		sub = append(sub, 0, 0, 1, 0xbe, 0, 2, 0xff, 0xff)
	}
}

func TestVobSubFiles(t *testing.T) {
	idx, sub := vobFiles(t)
	idx = strings.Replace(idx, "id: en, index: 1\n", "id: en, index: 1\ndelay: 00:00:00:500\n", 1)
	v, err := subtitle.OpenVobSub(strings.NewReader(idx), bytes.NewReader(sub))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Streams) != 1 || v.Streams[0].Language != "en" || len(v.Streams[0].Times) != 2 || v.Streams[0].Times[0] != 1500*time.Millisecond {
		t.Fatalf("%+v", v.Streams)
	}
	for i, want := range []string{"40,180 100x40", "40,20 240x200*"} {
		s, err := v.Screen(0, i)
		if err != nil {
			t.Fatal(err)
		}
		if got := describe(t, s); got != want || s.Start != v.Streams[0].Times[i] || s.End <= s.Start || s.Width != 320 {
			t.Errorf("screen %d: %q from %v to %v", i, got, s.Start, s.End)
		}
	}
	if _, err := v.Screen(0, 2); err == nil {
		t.Error("a screen past the end")
	}
	for _, bad := range []string{"", "size: 1x1\n", "timestamp: 00:00:00:000, filepos: 0\n", "id: en, index: 99\n", "id: en, index: 0\ntimestamp: x, filepos: 0\n"} {
		if _, err := subtitle.OpenVobSub(strings.NewReader(bad), nil); !errors.Is(err, subtitle.ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A file that ends early.
	short, err := subtitle.OpenVobSub(strings.NewReader(idx), bytes.NewReader(sub[:100]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := short.Screen(0, 0); !errors.Is(err, subtitle.ErrFormat) {
		t.Errorf("cut file: %v", err)
	}
}

func TestPictureLimits(t *testing.T) {
	track := media.Track{Codec: media.CodecPGS, Timescale: 1000}
	dec, err := subtitle.NewPictureDecoder(track)
	if err != nil {
		t.Fatal(err)
	}
	// An object larger than any screen.
	huge := segment(0x15, 0, 1, 0, 0xc0, 0, 0, 10, 0xff, 0xff, 0xff, 0xff, 0)
	if _, err := dec.Decode(media.Packet{Data: huge}); !errors.Is(err, subtitle.ErrFormat) {
		t.Errorf("huge object: %v", err)
	}
	// One small object, placed often enough to make too many pixels.
	c := append(append(u16(1920), u16(1080)...), 0x10, 0, 1, 0x80, 0, 0, 16)
	for range 16 {
		c = append(c, 0, 1, 0, 0, 0, 0, 0, 0)
	}
	data := append(segment(0x16, c...), segment(0x14, pgsColors...)...)
	data = append(data, segment(0x15, 0, 1, 0, 0xc0, 0, 0, 4, 0x0f, 0x00, 0x08, 0x00)...)
	data = append(data, segment(0x80)...)
	if _, err := dec.Decode(media.Packet{Data: data}); !errors.Is(err, subtitle.ErrTooLarge) {
		t.Errorf("many pixels: %v", err)
	}
	// The same with a Screen for each of them.
	data = append(segment(0x14, pgsColors...), segment(0x15, 0, 1, 0, 0xc0, 0, 0, 4, 0x0f, 0x00, 0x08, 0x00)...)
	for range 16 {
		c := append(append(u16(1920), u16(1080)...), 0x10, 0, 1, 0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0)
		data = append(append(data, segment(0x16, c...)...), segment(0x80)...)
	}
	if _, err := dec.Decode(media.Packet{Data: data}); !errors.Is(err, subtitle.ErrTooLarge) {
		t.Errorf("many Screens: %v", err)
	}
	for _, codec := range []string{media.CodecText, "dvb_subtitle"} {
		if _, err := subtitle.NewPictureDecoder(media.Track{Codec: codec, Timescale: 1000}); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", codec, err)
		}
	}
}

func FuzzPictures(f *testing.F) {
	f.Add(displaySet(320, 240, 2, testShows[2].objects...), false)
	d, err := os.Open("testdata/vob.mkv")
	if err != nil {
		f.Fatal(err)
	}
	m, err := demux.Open(d)
	if err != nil {
		f.Fatal(err)
	}
	p, err := m.ReadPacket()
	if err != nil {
		f.Fatal(err)
	}
	d.Close()
	f.Add(p.Data, true)
	f.Fuzz(func(t *testing.T, data []byte, vob bool) {
		tr := media.Track{Codec: media.CodecPGS, Timescale: 1000}
		if vob {
			tr.Codec = media.CodecVobSub
		}
		dec, err := subtitle.NewPictureDecoder(tr)
		if err != nil {
			t.Fatal(err)
		}
		// Twice, so that the second meets what the first left.
		for range 2 {
			dec.Decode(media.Packet{Data: data})
		}
	})
}

func FuzzVobSubFiles(f *testing.F) {
	idx, sub := vobFiles(f)
	f.Add(idx, sub)
	f.Fuzz(func(t *testing.T, idx string, sub []byte) {
		v, err := subtitle.OpenVobSub(strings.NewReader(idx), bytes.NewReader(sub))
		if err != nil {
			return
		}
		for i, s := range v.Streams {
			for n := range min(len(s.Times), 20) {
				v.Screen(i, n)
			}
		}
	})
}
