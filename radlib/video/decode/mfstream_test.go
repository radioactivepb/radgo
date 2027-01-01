package decode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
)

// mfTracks returns the video track and its first packet of each clip.
func mfTracks(t testing.TB) map[string]struct {
	track  media.Track
	packet media.Packet
} {
	t.Helper()
	out := map[string]struct {
		track  media.Track
		packet media.Packet
	}{}
	for _, name := range []string{"h264.mp4", "h265.mp4", "h265-10.mp4", "vp9.webm", "vp9-10.mp4", "av1.mp4"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var r media.Demuxer
		if strings.HasSuffix(name, ".mp4") {
			r, err = mp4.NewReader(bytes.NewReader(data))
		} else {
			r, err = matroska.NewReader(bytes.NewReader(data))
		}
		if err != nil {
			t.Fatal(err)
		}
		v := out[name]
		v.track = r.Tracks()[0]
		if v.packet, err = r.ReadPacket(); err != nil {
			t.Fatal(err)
		}
		v.packet.Data = slices.Clone(v.packet.Data)
		out[name] = v
	}
	return out
}

func TestMFParseClips(t *testing.T) {
	clips := mfTracks(t)
	for name, want := range map[string]struct {
		nal, bits int
		sets      []int // types of the parameter sets
	}{
		"h264.mp4":    {4, 8, []int{7, 8}},
		"h265.mp4":    {4, 8, []int{32, 33, 34}},
		"h265-10.mp4": {4, 10, []int{32, 33, 34}},
		"vp9.webm":    {0, 8, nil},
		"vp9-10.mp4":  {0, 10, nil},
		"av1.mp4":     {0, 8, nil},
	} {
		c := clips[name]
		s, err := mfParse(c.track)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var types []int
		for _, u := range bytes.Split(s.params, mfStart) {
			switch {
			case len(u) == 0:
			case s.hevc:
				if n := int(u[0] >> 1 & 63); n != 39 { // x265 may add SEI
					types = append(types, n)
				}
			default:
				types = append(types, int(u[0]&31))
			}
		}
		if s.nal != want.nal || s.bits != want.bits || !slices.Equal(types, want.sets) {
			t.Errorf("%s: length %d, %d bits, sets %v, want %d, %d, %v", name, s.nal, s.bits, types, want.nal, want.bits, want.sets)
		}
		if name == "vp9.webm" || name == "vp9-10.mp4" {
			if d, _, ok := mfVP9Header(c.packet.Data); !ok || d != want.bits {
				t.Errorf("%s: the key frame says %d bits, %v", name, d, ok)
			}
		}
		if s.nal == 0 {
			continue
		}
		// The samples become NAL units with start codes, and nothing is lost.
		out, err := mfAnnexB(nil, c.packet.Data, s.nal, s.params, s.hevc)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		units := 0
		for p := c.packet.Data; len(p) >= 4; p = p[4+int(binary.BigEndian.Uint32(p)):] {
			units++
		}
		if got, want := len(out), len(s.params)+len(c.packet.Data); got != want || bytes.Count(out, mfStart) < units+len(types) {
			t.Errorf("%s: %d bytes, want %d", name, got, want)
		}
	}
}

func TestMFParseRefused(t *testing.T) {
	clips := mfTracks(t)
	avc := slices.Clone(clips["h264.mp4"].track.CodecPrivate)
	hevc := slices.Clone(clips["h265.mp4"].track.CodecPrivate)
	hevc422 := slices.Clone(hevc)
	hevc422[16] = 0xfc | 2
	hevc12 := slices.Clone(hevc)
	hevc12[17] = 0xf8 | 4
	// The SPS of High 10: profile 110, 4:2:0, 10 bits.
	high10 := []byte{1, 110, 0, 30, 0xff, 0xe1, 0, 6, 0x67, 110, 0, 30, 0xa6, 0xc0, 0}
	for name, k := range map[string]media.Track{
		"a short avcC":  {Codec: media.CodecH264, CodecPrivate: avc[:9]},
		"a bad avcC":    {Codec: media.CodecH264, CodecPrivate: []byte{2, 0, 0, 0, 0, 0, 0, 0}},
		"High 10":       {Codec: media.CodecH264, CodecPrivate: high10},
		"a short hvcC":  {Codec: media.CodecH265, CodecPrivate: hevc[:22]},
		"4:2:2":         {Codec: media.CodecH265, CodecPrivate: hevc422},
		"12 bits":       {Codec: media.CodecH265, CodecPrivate: hevc12},
		"VP9 of 4:4:4":  {Codec: media.CodecVP9, CodecPrivate: []byte{1, 0, 0, 0, 1, 30, 0x86, 1, 1, 1, 0, 0}},
		"AV1 of 12 bit": {Codec: media.CodecAV1, CodecPrivate: []byte{0x81, 0x40, 0x6c, 0}},
		"gray AV1":      {Codec: media.CodecAV1, CodecPrivate: []byte{0x81, 0x00, 0x1c, 0}},
		"VP8":           {Codec: media.CodecVP8},
	} {
		if _, err := mfParse(k); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// Annex B in the track is taken as it is.
	params := []byte{0, 0, 0, 1, 0x67, 1, 2}
	s, err := mfParse(media.Track{Codec: media.CodecH264, CodecPrivate: params})
	if err != nil || s.nal != 0 || !bytes.Equal(s.params, params) {
		t.Errorf("Annex B: %+v, %v", s, err)
	}
}

func TestMFAnnexB(t *testing.T) {
	params := []byte{0, 0, 0, 1, 7, 7}
	sample := []byte{0, 2, 9, 0xf0, 0, 0, 0, 3, 5, 1, 2} // a delimiter and a slice
	got, err := mfAnnexB(nil, sample, 2, params, false)
	want := []byte{0, 0, 0, 1, 9, 0xf0, 0, 0, 0, 1, 7, 7, 0, 0, 0, 1, 5, 1, 2}
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("% x, %v, want % x", got, err, want)
	}
	hevc := []byte{3, 35 << 1, 1, 0x50, 2, 19 << 1, 1}
	got, err = mfAnnexB(nil, hevc, 1, params, true)
	want = []byte{0, 0, 0, 1, 35 << 1, 1, 0x50, 0, 0, 0, 1, 7, 7, 0, 0, 0, 1, 19 << 1, 1}
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("HEVC: % x, %v, want % x", got, err, want)
	}
	for _, bad := range [][]byte{{0, 0, 0}, {0, 0, 0, 9, 1}, {0xff, 0xff, 0xff, 0xff}} {
		if _, err := mfAnnexB(nil, bad, 4, nil, false); !errors.Is(err, ErrData) {
			t.Errorf("% x: %v", bad, err)
		}
	}
}

func TestMFTimes(t *testing.T) {
	var times mfTimes
	p := mfPacket{time: -time.Second, key: true}
	a, b := times.add(p), times.add(mfPacket{time: -time.Second})
	if a == b || a < 0 || times.get(a) != p || times.get(b).key {
		t.Errorf("two packets of one time: %d, %d", a, b)
	}
	// A time that isn't known is turned back.
	if got := times.get(mfTicks(3 * time.Second)).time; got != 3*time.Second {
		t.Errorf("unknown time: %v", got)
	}
	for i := range 3 * mfKept {
		at := times.add(mfPacket{time: time.Duration(i) * time.Millisecond})
		if times.get(at).time != time.Duration(i)*time.Millisecond {
			t.Fatalf("packet %d", i)
		}
	}
	if len(times.m) > mfKept {
		t.Errorf("%d kept", len(times.m))
	}
	times.clear()
	if len(times.m) != 0 || times.add(p) != a {
		t.Error("clear")
	}
}

func TestMFColor(t *testing.T) {
	// BT.2020 with PQ, limited range, as Media Foundation numbers them.
	got := mfSystemColor(9, 15, 4, 2)
	if want := (media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if got := mfSystemColor(100, 100, 100, 1); got != (media.ColorInfo{FullRange: true}) {
		t.Errorf("unknown numbers: %+v", got)
	}
	bt709 := media.ColorInfo{Primaries: 1, Transfer: 1, Matrix: 1}
	full := media.ColorInfo{Primaries: 9, Matrix: 9, FullRange: true}
	if got := mfColor(bt709, full, mfSystemColor(9, 15, 4, 1)); got != bt709 {
		t.Errorf("the track says %+v, got %+v", bt709, got)
	}
	// The stream fills in what the system leaves out.
	system := media.ColorInfo{Primaries: 9, Transfer: 16}
	if got, want := mfColor(media.ColorInfo{}, full, system), (media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9, FullRange: true}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	for v, want := range map[uint32]video.ChromaSite{
		0: video.ChromaUnknown, 1: video.ChromaCenter, 5: video.ChromaLeft, 7: video.ChromaTopLeft, 6: video.ChromaTopLeft,
	} {
		if got := mfSiting(v); got != want {
			t.Errorf("siting %d: %d, want %d", v, got, want)
		}
	}
}

// The colours of the clips that say theirs only in the stream.
func TestMFStreamColor(t *testing.T) {
	clips := mfTracks(t)
	s, err := mfParse(clips["h265-10.mp4"].track)
	if want := (media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}); err != nil || s.color != want {
		t.Errorf("%+v, %v, want %+v", s.color, err, want)
	}
	// And from the samples, as for a stream with its sets inside them.
	data, err := mfAnnexB(nil, clips["h265-10.mp4"].packet.Data, s.nal, s.params, true)
	other := mfStream{}
	other.sequence(data)
	if err != nil || other.color != s.color {
		t.Errorf("from the samples: %+v, %v", other.color, err)
	}
	if _, c, ok := mfVP9Header([]byte{0x82, 0x49, 0x83, 0x42, 0x50, 0, 0}); !ok || c != (media.ColorInfo{Matrix: 1, FullRange: true}) {
		t.Errorf("VP9 of BT.709: %+v, %v", c, ok)
	}
}

// mfPicture returns a buffer of NV12 or P010 of 8 x 6 with rows stride bytes
// apart, whose bytes say their row and column, upright or bottom up.
func mfPicture(stride int, bottomUp bool) []byte {
	mem := make([]byte, stride*9)
	for r := range 9 {
		at := r
		if bottomUp {
			if r < 6 {
				at = 5 - r
			} else {
				at = 6 + (8 - r)
			}
		}
		for x := range stride {
			mem[at*stride+x] = byte(r<<4 | x&15)
		}
	}
	return mem
}

func TestMFPlanes(t *testing.T) {
	for _, format := range []video.Format{video.NV12, video.P010} {
		for _, bottomUp := range []bool{false, true} {
			stride := 10 * format.SampleBytes()
			l := mfLayout{format: format, codedW: 8, codedH: 6}
			l.crop(2, 2, 5, 3)
			pitch := stride
			if bottomUp {
				pitch = -stride
			}
			planes, err := l.planes(mfPicture(stride, bottomUp), pitch, 6)
			if err != nil {
				t.Fatal(err)
			}
			bps := format.SampleBytes()
			f := &video.Frame{Width: l.w, Height: l.h, Format: format}
			planes.copyTo(f, make([]byte, planes.size()))
			if err := f.Check(); err != nil {
				t.Fatal(err)
			}
			for y := range 3 {
				if got, want := f.Planes[0][y*f.Stride[0]], byte((y+2)<<4|2*bps); got != want {
					t.Errorf("%v bottom up %v, luma row %d: %#x, want %#x", format, bottomUp, y, got, want)
				}
			}
			for y := range 2 {
				if got, want := f.Planes[1][y*f.Stride[1]], byte((y+7)<<4|2*bps); got != want {
					t.Errorf("%v bottom up %v, chroma row %d: %#x, want %#x", format, bottomUp, y, got, want)
				}
			}
			d := &video.Frame{Width: l.w, Height: l.h, Format: format}
			if planes.direct(d) == bottomUp {
				t.Errorf("direct with a pitch of %d", pitch)
			}
			if !bottomUp {
				if err := d.Check(); err != nil || d.Planes[0][0] != f.Planes[0][0] || d.Planes[1][d.Stride[1]] != f.Planes[1][f.Stride[1]] {
					t.Errorf("direct: %v", err)
				}
			}
			// A buffer that is too short, rows too close, too few rows.
			if _, err := l.planes(mfPicture(stride, bottomUp)[:stride*7], pitch, 6); err == nil {
				t.Error("a short buffer")
			}
			if _, err := l.planes(mfPicture(stride, bottomUp), 4, 6); err == nil {
				t.Error("rows too close")
			}
			if _, err := l.planes(mfPicture(stride, bottomUp), pitch, 4); err == nil {
				t.Error("too few rows")
			}
		}
	}
}

func TestMFLayout(t *testing.T) {
	l := mfLayout{codedW: 1920, codedH: 1088}
	l.crop(0, 0, 1920, 1080)
	if l.w != 1920 || l.h != 1080 {
		t.Errorf("%d x %d", l.w, l.h)
	}
	l.crop(8, 8, 1920, 1080) // past the edge: all of it
	if l.x != 0 || l.w != 1920 || l.h != 1088 {
		t.Errorf("an aperture that doesn't fit: %+v", l)
	}
	l.crop(0, 0, 720, 576)
	l.parN, l.parD = 64, 45
	if w, h := l.render(media.Track{}); w != 1024 || h != 576 {
		t.Errorf("shape of the stream: %d x %d", w, h)
	}
	// The container's shape wins.
	if w, h := l.render(media.Track{Width: 720, Height: 576, DisplayWidth: 768, DisplayHeight: 576}); w != 768 || h != 576 {
		t.Errorf("shape of the track: %d x %d", w, h)
	}
	l.parN, l.parD = 1, 1
	if w, h := l.render(media.Track{}); w != 0 || h != 0 {
		t.Errorf("square pixels: %d x %d", w, h)
	}
}

func FuzzMFSetup(f *testing.F) {
	for _, c := range mfTracks(f) {
		f.Add(c.track.CodecPrivate, c.packet.Data)
	}
	f.Fuzz(func(t *testing.T, private, packet []byte) {
		for _, codec := range []string{media.CodecH264, media.CodecH265, media.CodecVP9, media.CodecAV1} {
			s, err := mfParse(media.Track{Codec: codec, CodecPrivate: private})
			if err != nil {
				continue
			}
			out, _ := mfAnnexB(nil, packet, s.nal, s.params, s.hevc)
			if len(out) > len(s.params)+4*len(packet)+4 {
				t.Errorf("%d bytes of a packet of %d", len(out), len(packet))
			}
		}
		mfVP9Header(packet)
		mfSPS(private)
		(&mfStream{}).sequence(packet)
	})
}

func FuzzMFPlanes(f *testing.F) {
	f.Add(uint16(64), uint16(48), int16(2), int16(2), int16(32), int16(32), 64, 48, 4608, false)
	f.Fuzz(func(t *testing.T, cw, ch uint16, x, y, w, h int16, pitch, height, size int, wide bool) {
		l := mfLayout{format: video.NV12, codedW: int(cw), codedH: int(ch)}
		if wide {
			l.format = video.P010
		}
		if l.codedW == 0 || l.codedH == 0 || l.codedW > 4096 || l.codedH > 4096 {
			return
		}
		l.crop(int(x), int(y), int(w), int(h))
		planes, err := l.planes(make([]byte, min(max(size, 0), 1<<20)), pitch, height)
		if err != nil {
			return
		}
		fr := &video.Frame{Width: l.w, Height: l.h, Format: l.format}
		planes.copyTo(fr, make([]byte, planes.size()))
		if err := fr.Check(); err != nil {
			t.Error(err)
		}
		if d := (&video.Frame{Width: l.w, Height: l.h, Format: l.format}); planes.direct(d) && d.Check() != nil {
			t.Error("direct", d.Check())
		}
	})
}
