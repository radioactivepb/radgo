package caf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/opus"
)

func load(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// onlyReader hides Seek.
type onlyReader struct{ r io.Reader }

func (r onlyReader) Read(b []byte) (int, error) { return r.r.Read(b) }

func open(t testing.TB, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func packets(t testing.TB, r *Reader) []media.Packet {
	t.Helper()
	var all []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return all
		}
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
}

func joined(all []media.Packet) []byte {
	var b []byte
	for _, p := range all {
		b = append(b, p.Data...)
	}
	return b
}

// tone is what gen.sh puts into the files.
func tone(frame, channel int) float64 {
	x := 2 * math.Pi * float64(frame) / 48000
	if channel == 0 {
		return 0.5 * math.Sin(440*x)
	}
	return 0.4 * math.Sin(660*x)
}

// sample decodes one sample of uncompressed sound.
func sample(b []byte, f media.PCMFormat) float64 {
	var v uint64
	for i := range b {
		if f.BigEndian {
			v = v<<8 | uint64(b[i])
		} else {
			v |= uint64(b[i]) << (8 * i)
		}
	}
	if f.Float {
		if len(b) == 4 {
			return float64(math.Float32frombits(uint32(v)))
		}
		return math.Float64frombits(v)
	}
	shift := 64 - 8*len(b)
	return float64(int64(v<<shift)) / (1 << 63)
}

func TestPCM(t *testing.T) {
	for _, c := range []struct {
		name   string
		frames int
		format media.PCMFormat
		within float64
	}{
		{"s16.caf", 4800, media.PCMFormat{BitsPerSample: 16}, 2.0 / (1 << 15)},
		{"s24be.caf", 2400, media.PCMFormat{BitsPerSample: 24, BigEndian: true}, 2.0 / (1 << 23)},
		{"f32.caf", 2400, media.PCMFormat{BitsPerSample: 32, Float: true, BigEndian: true}, 1e-6},
		{"s8.caf", 2400, media.PCMFormat{BitsPerSample: 8, Signed: true}, 2.0 / (1 << 7)},
	} {
		r := open(t, load(t, c.name))
		track := r.Tracks()[0]
		width := c.format.BitsPerSample / 8
		if track.ID != 1 || track.Kind != media.KindAudio || !track.Default || track.Codec != media.CodecPCM || track.PCM != c.format ||
			track.SampleRate != 48000 || track.Timescale != 48000 || track.Channels != 2 || track.Duration != int64(c.frames) || track.CodecDelay != 0 {
			t.Fatalf("%s: track %+v", c.name, track)
		}
		all := packets(t, r)
		pos := int64(0)
		for _, p := range all {
			if p.PTS != pos || p.DTS != pos || !p.Key || p.Track != 1 || p.Duration != int64(len(p.Data)/(2*width)) || p.Duration > pcmFrames {
				t.Fatalf("%s: packet %d at %d, %d frames", c.name, p.PTS, pos, p.Duration)
			}
			pos += p.Duration
		}
		data := joined(all)
		if len(data) != c.frames*2*width {
			t.Fatalf("%s: %d bytes", c.name, len(data))
		}
		for i := range c.frames * 2 {
			got := sample(data[i*width:][:width], c.format)
			if want := tone(i/2, i%2); math.Abs(got-want) > c.within {
				t.Fatalf("%s: sample %d is %v, not %v", c.name, i, got, want)
			}
		}
		if _, err := r.ReadPacket(); err != io.EOF {
			t.Fatalf("%s: %v behind the end", c.name, err)
		}
	}
}

func TestOtherFormats(t *testing.T) {
	r := open(t, load(t, "ulaw.caf"))
	track := r.Tracks()[0]
	if track.Codec != "ulaw" || track.PCM.BitsPerSample != 8 || track.Duration != 2400 || r.Layout() != audio.FrontLeft|audio.FrontRight {
		t.Fatalf("%+v %v", track, r.Layout())
	}
	if n := len(joined(packets(t, r))); n != 4800 {
		t.Fatal(n, "bytes of mu-law")
	}
	r = open(t, load(t, "surround.caf"))
	track = r.Tracks()[0]
	want := audio.FrontLeft | audio.FrontRight | audio.FrontCenter | audio.LowFrequency | audio.BackLeft | audio.BackRight
	if track.Channels != 6 || track.Codec != media.CodecPCM || track.Duration != 480 || r.Layout() != want {
		t.Fatalf("%+v %v", track, r.Layout())
	}
}

// decode reads a whole decoder.
func decode(t *testing.T, s audio.Source) []float32 {
	t.Helper()
	var all []float32
	buf := make([]float32, 4096)
	for {
		n, err := s.ReadFloat32(buf)
		all = append(all, buf[:n]...)
		if err == io.EOF {
			return all
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// likeness is the correlation of the decoded sound with the tones, at the
// best delay up to 2500 frames.
func likeness(pcm []float32, channels int) float64 {
	best := 0.0
	for delay := range 2500 {
		var xy, xx, yy float64
		for i := 0; i < 2000 && (i+delay)*channels < len(pcm); i++ {
			x, y := float64(pcm[(i+delay)*channels]), tone(i, 0)
			xy, xx, yy = xy+x*y, xx+x*x, yy+y*y
		}
		if xx > 0 && yy > 0 {
			best = max(best, xy/math.Sqrt(xx*yy))
		}
	}
	return best
}

func TestCompressed(t *testing.T) {
	r := open(t, load(t, "alac.caf"))
	track := r.Tracks()[0]
	config := track.CodecPrivate
	if track.Codec != "alac" || len(config) != 24 || binary.BigEndian.Uint32(config) != 4096 || config[5] != 16 || config[9] != 2 ||
		binary.BigEndian.Uint32(config[20:]) != 48000 || track.PCM.BitsPerSample != 16 || track.Duration != 2*4096 {
		// FFmpeg counts whole packets as valid; the last one holds less.
		t.Fatalf("%+v", track)
	}
	all := packets(t, r)
	if len(all) != 2 || all[0].Duration != 4096 || all[1].PTS != 4096 || all[0].Pos+int64(len(all[0].Data)) != all[1].Pos {
		t.Fatalf("%d packets", len(all))
	}

	r = open(t, load(t, "flac.caf"))
	track = r.Tracks()[0]
	if track.Codec != media.CodecFLAC || len(track.CodecPrivate) != 42 || string(track.CodecPrivate[:4]) != "fLaC" {
		t.Fatalf("%+v", track)
	}
	f, err := flac.NewTrackReader(r, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	pcm := decode(t, f)
	if f.Format().BitsPerSample != 16 || len(pcm) != 2*4800 {
		t.Fatal(f.Format(), len(pcm))
	}
	for i, v := range pcm {
		if math.Abs(float64(v)-tone(i/2, i%2)) > 2.0/(1<<15) {
			t.Fatalf("FLAC sample %d is %v, not %v", i, v, tone(i/2, i%2))
		}
	}

	r = open(t, load(t, "opus.caf"))
	track = r.Tracks()[0]
	if track.Codec != media.CodecOpus || len(track.CodecPrivate) != 19 || track.SeekPreroll != 80*int64(time.Millisecond) {
		t.Fatalf("%+v", track)
	}
	o, err := opus.NewTrackReader(r, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pcm = decode(t, o); len(pcm) < 2*4800 || likeness(pcm, 2) < 0.95 {
		t.Fatal(len(pcm), likeness(pcm, 2))
	}

	r = open(t, load(t, "mp3.caf"))
	if track = r.Tracks()[0]; track.Codec != media.CodecMP3 {
		t.Fatalf("%+v", track)
	}
	m, err := mp3.NewTrackReader(r, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pcm = decode(t, m); len(pcm) < 2*4800 || likeness(pcm, 2) < 0.95 {
		t.Fatal(len(pcm), likeness(pcm, 2))
	}
}

var files = []string{"s16.caf", "s24be.caf", "f32.caf", "s8.caf", "ulaw.caf", "surround.caf", "alac.caf", "flac.caf", "opus.caf", "mp3.caf"}

// same compares what two readers give.
func same(a, b []media.Packet) bool {
	return slices.EqualFunc(a, b, func(x, y media.Packet) bool {
		return x.PTS == y.PTS && x.Duration == y.Duration && x.Pos == y.Pos && bytes.Equal(x.Data, y.Data)
	})
}

func TestSeek(t *testing.T) {
	for _, name := range files {
		r := open(t, load(t, name))
		track := r.Tracks()[0]
		all := packets(t, r)
		end := all[len(all)-1].PTS + all[len(all)-1].Duration
		for _, frame := range []int64{-100000, -1, 0, 1, 959, 960, 1151, 1152, 2000, 4095, 4096, end - 1, end, end + 100000, 100, 0} {
			// The middle of the frame, which is exact after rounding.
			at := time.Duration((float64(frame) + 0.5) * float64(time.Second) / float64(track.Timescale))
			if err := r.Seek(1, at); err != nil {
				t.Fatal(name, err)
			}
			goal := max(media.FromDuration(at, track.Timescale)+track.CodecDelay, 0)
			want := 0
			for want+1 < len(all) && all[want+1].PTS <= goal {
				want++
			}
			if got := packets(t, r); !same(got, all[want:]) {
				t.Fatalf("%s: seek to frame %d gives %d packets from %d, not %d from %d", name, frame, len(got), got[0].PTS, len(all)-want, all[want].PTS)
			}
		}
		for _, at := range []time.Duration{math.MinInt64, math.MaxInt64} {
			if err := r.Seek(0, at); err != nil {
				t.Fatal(name, err)
			}
			if got := packets(t, r); at < 0 && !same(got, all) || at > 0 && !same(got, all[len(all)-1:]) {
				t.Fatalf("%s: seek to %v gives %d packets", name, at, len(got))
			}
		}
		if err := r.Seek(2, 0); err == nil {
			t.Fatal(name, "there is no track 2")
		}
	}
}

func TestNoSeek(t *testing.T) {
	for _, name := range files {
		b := load(t, name)
		whole := open(t, b)
		all := packets(t, whole)
		r, err := NewReader(onlyReader{bytes.NewReader(b)})
		// FFmpeg puts the table of packets of different sizes behind them.
		if name == "alac.caf" || name == "flac.caf" || name == "opus.caf" || name == "mp3.caf" {
			if err == nil {
				// It can be that the sizes are all the same.
				t.Fatalf("%s: read from a pipe: %+v", name, r.Tracks()[0])
			}
			if !errors.Is(err, media.ErrUnsupported) {
				t.Fatal(name, err)
			}
			// With the table first it works.
			r, err = NewReader(onlyReader{bytes.NewReader(tableFirst(b))})
		}
		if err != nil {
			t.Fatal(name, err)
		}
		a, c := r.Tracks()[0], whole.Tracks()[0]
		if a.Codec != c.Codec || !bytes.Equal(a.CodecPrivate, c.CodecPrivate) || a.Duration != c.Duration && c.Codec != media.CodecPCM {
			t.Fatalf("%s: %+v, with Seek %+v", name, a, c)
		}
		got := packets(t, r)
		if len(got) != len(all) || !bytes.Equal(joined(got), joined(all)) {
			t.Fatalf("%s: %d packets without Seek, %d with", name, len(got), len(all))
		}
		if _, err := r.ReadPacket(); err != io.EOF {
			t.Fatal(name, err)
		}
		if err := r.Seek(0, 0); err == nil || err.Error() != "caf: Seek needs an io.ReadSeeker" {
			t.Fatal(name, err)
		}
	}
}

// chunk is one chunk of a file.
type chunk struct {
	id   string
	body []byte
}

func split(b []byte) []chunk {
	var all []chunk
	for b = b[8:]; len(b) >= 12; {
		n := int(binary.BigEndian.Uint64(b[4:]))
		all = append(all, chunk{string(b[:4]), b[12:][:n]})
		b = b[12+n:]
	}
	return all
}

func file(chunks ...chunk) []byte {
	b := []byte("caff\x00\x01\x00\x00")
	for _, c := range chunks {
		b = append(b, c.id...)
		b = binary.BigEndian.AppendUint64(b, uint64(len(c.body)))
		b = append(b, c.body...)
	}
	return b
}

// tableFirst moves the packet table before the packets.
func tableFirst(b []byte) []byte {
	all := split(b)
	slices.SortStableFunc(all, func(x, y chunk) int {
		rank := func(c chunk) int {
			switch c.id {
			case "desc":
				return 0
			case "data":
				return 2
			}
			return 1
		}
		return rank(x) - rank(y)
	})
	return file(all...)
}

func desc(rate float64, format string, flags, bytesPerPacket, frames, channels, bits uint32) chunk {
	b := binary.BigEndian.AppendUint64(nil, math.Float64bits(rate))
	b = append(b, format...)
	for _, v := range []uint32{flags, bytesPerPacket, frames, channels, bits} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return chunk{"desc", b}
}

func number(b []byte, v int) []byte {
	var t []byte
	for t = []byte{byte(v & 0x7f)}; v > 0x7f; {
		v >>= 7
		t = append(t, byte(v&0x7f|0x80))
	}
	slices.Reverse(t)
	return append(b, t...)
}

// table makes a "pakt" chunk. A size or length that all packets share is
// left out of the entries.
func table(sizes, lengths []int, packets, valid, priming int) chunk {
	b := binary.BigEndian.AppendUint64(nil, uint64(packets))
	b = binary.BigEndian.AppendUint64(b, uint64(valid))
	b = binary.BigEndian.AppendUint32(b, uint32(priming))
	b = binary.BigEndian.AppendUint32(b, 0)
	for i := range max(len(sizes), len(lengths)) {
		if sizes != nil {
			b = number(b, sizes[i])
		}
		if lengths != nil {
			b = number(b, lengths[i])
		}
	}
	return chunk{"pakt", b}
}

func data(b []byte) chunk { return chunk{"data", append([]byte{0, 0, 0, 0}, b...)} }

func box(typ string, body ...byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

// esds makes the cookie of an AAC stream: an ES_Descriptor, with the
// lengths in four bytes as Apple writes them.
func esds(config []byte) []byte {
	descriptor := func(tag byte, body []byte) []byte {
		return append([]byte{tag, 0x80, 0x80, 0x80, byte(len(body))}, body...)
	}
	dc := append([]byte{0x40, 0x15, 0, 0x18, 0, 0, 1, 0xf4, 0, 0, 1, 0xf4, 0}, descriptor(5, config)...)
	es := append([]byte{0, 0, 0}, descriptor(4, dc)...)
	es = append(es, descriptor(6, []byte{2})...)
	return descriptor(3, es)
}

func TestAACAndALACCookies(t *testing.T) {
	config := []byte{0x11, 0x90}
	alac := []byte{0, 0, 0x10, 0, 0, 24, 40, 10, 14, 2, 0, 0, 0, 0, 0x40, 0x04, 0, 1, 0x77, 0, 0, 0, 0xbb, 0x80}
	chanAtom := box("chan", 0, 0, 0, 0, 0, 0x65, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0)
	wrapped := slices.Concat(box("frma", []byte("mp4a")...), box("mp4a", 0, 0, 0, 0), box("esds", append([]byte{0, 0, 0, 0}, esds(config)...)...), box("\x00\x00\x00\x00"))
	for _, c := range []struct {
		format, codec  string
		cookie, result []byte
	}{
		{"aac ", media.CodecAAC, esds(config), config},
		{"aac ", media.CodecAAC, wrapped, config},
		{"aac ", media.CodecAAC, box("wave", wrapped...), config},
		{"aach", media.CodecAAC, esds(config), config},
		{"aac ", media.CodecAAC, nil, nil},
		{"aac ", media.CodecAAC, []byte{3, 2, 0, 0}, nil},
		{"alac", "alac", alac, alac},
		{"alac", "alac", slices.Concat(alac, chanAtom), alac},
		{"alac", "alac", slices.Concat(box("frma", []byte("alac")...), box("alac", append([]byte{0, 0, 0, 0}, alac...)...), box("\x00\x00\x00\x00")), alac},
		{"alac", "alac", box("alac", append([]byte{0, 0, 0, 0}, alac...)...), alac},
		{"alac", "alac", alac[:23], nil},
		{"alac", "alac", box("frma", []byte("alac")...), nil},
	} {
		// Packets of 1024 frames and different sizes, 2112 frames of them
		// priming.
		sizes := []int{3, 200, 1, 40000, 2}
		var all []byte
		for i, n := range sizes {
			all = append(all, bytes.Repeat([]byte{byte(i + 1)}, n)...)
		}
		b := file(desc(48000, c.format, 0, 0, 1024, 2, 0), chunk{"kuki", c.cookie}, table(sizes, nil, 5, 2000, 2112), data(all))
		r := open(t, b)
		track := r.Tracks()[0]
		if track.Codec != c.codec || !bytes.Equal(track.CodecPrivate, c.result) || track.CodecDelay != 2112 || track.Duration != 2000 {
			t.Fatalf("%s %x: %+v", c.format, c.cookie, track)
		}
		got := packets(t, r)
		if len(got) != 5 || !bytes.Equal(joined(got), all) || got[4].PTS != 4096 || len(got[3].Data) != 40000 {
			t.Fatal(c.format, len(got))
		}
		// Presentation time: 0 is behind the priming, in the third packet.
		for at, first := range map[time.Duration]int64{0: 2048, -time.Second: 0, -time.Duration(1100) * time.Second / 48000: 0, time.Second: 4096} {
			if err := r.Seek(1, at); err != nil {
				t.Fatal(err)
			}
			if p, err := r.ReadPacket(); err != nil || p.PTS != first {
				t.Fatalf("%v: packet at %d, %v", at, p.PTS, err)
			}
		}
	}
}

// Packets with different lengths, and many of them, so that the index of
// the table is used.
func TestTable(t *testing.T) {
	var sizes, lengths []int
	var all []byte
	for i := range 2000 {
		sizes = append(sizes, i%7)
		lengths = append(lengths, i*37%201)
		all = append(all, bytes.Repeat([]byte{byte(i)}, i%7)...)
	}
	for _, c := range []struct {
		bytesPerPacket, frames uint32
		sizes, lengths         []int
	}{{0, 0, sizes, lengths}, {0, 100, sizes, nil}, {4, 0, nil, lengths}} {
		payload := all
		if c.sizes == nil {
			payload = make([]byte, 4*2000)
		}
		b := file(desc(8000, "test", 0, c.bytesPerPacket, c.frames, 1, 0), table(c.sizes, c.lengths, 2000, 0, 0), data(payload))
		r := open(t, b)
		got := packets(t, r)
		if len(got) != 2000 || r.Tracks()[0].Codec != "test" {
			t.Fatal(len(got), "packets")
		}
		pos, off := int64(0), 0
		for i, p := range got {
			size, length := int(c.bytesPerPacket), int(c.frames)
			if c.sizes != nil {
				size = c.sizes[i]
			}
			if c.lengths != nil {
				length = c.lengths[i]
			}
			if p.PTS != pos || p.Duration != int64(length) || !bytes.Equal(p.Data, payload[off:off+size]) {
				t.Fatal("packet", i)
			}
			pos, off = pos+int64(length), off+size
		}
		for i := 0; i < len(got); i += 97 {
			goal := got[i].PTS
			want := i
			for want+1 < len(got) && got[want+1].PTS <= goal {
				want++
			}
			if err := r.Seek(0, time.Duration(goal)*time.Second/8000); err != nil {
				t.Fatal(err)
			}
			p, err := r.ReadPacket()
			if err != nil || p.PTS != goal || p.Pos != got[want].Pos {
				t.Fatalf("seek to %d: packet at %d, %d, %v", goal, p.PTS, p.Pos, err)
			}
		}
		// A table that ends early ends the packets.
		short := split(b)
		short[1].body = short[1].body[:len(short[1].body)/2]
		if n := len(packets(t, open(t, file(short...)))); n < 400 || n >= 2000 {
			t.Fatal(n, "packets of half a table")
		}
	}
}

func TestErrors(t *testing.T) {
	pcm := desc(48000, "lpcm", 2, 4, 1, 2, 16)
	good := data(make([]byte, 16))
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"empty":          {nil, ErrFormat},
		"not CAF":        {[]byte("RIFF....WAVE"), ErrFormat},
		"no chunks":      {file(), ErrFormat},
		"no data":        {file(pcm), ErrFormat},
		"data first":     {file(good, pcm), ErrFormat},
		"short desc":     {file(chunk{"desc", pcm.body[:31]}, good), ErrFormat},
		"short data":     {file(pcm, chunk{"data", []byte{0, 0}}), ErrFormat},
		"no channels":    {file(desc(48000, "lpcm", 2, 4, 1, 0, 16), good), ErrFormat},
		"channels":       {file(desc(48000, "lpcm", 2, 4, 1, 1025, 16), good), ErrTooLarge},
		"no rate":        {file(desc(0, "lpcm", 2, 4, 1, 2, 16), good), ErrFormat},
		"NaN rate":       {file(desc(math.NaN(), "lpcm", 2, 4, 1, 2, 16), good), ErrFormat},
		"huge packets":   {file(desc(48000, "lpcm", 2, 1<<30, 1, 2, 16), good), ErrTooLarge},
		"no table":       {file(desc(48000, "aac ", 0, 0, 1024, 2, 0), good), ErrFormat},
		"short table":    {file(desc(48000, "aac ", 0, 0, 1024, 2, 0), chunk{"pakt", make([]byte, 23)}, good), ErrFormat},
		"huge cookie":    {file(pcm, chunk{"kuki", make([]byte, maxCookie+1)}, good), ErrTooLarge},
		"negative chunk": {append(file(pcm), "free\xff\xff\xff\xff\xff\xff\xff\xfe"...), ErrFormat},
		"chunks":         {file(append([]chunk{pcm}, make4097()...)...), ErrTooLarge},
	} {
		for _, in := range []io.Reader{bytes.NewReader(c.b), onlyReader{bytes.NewReader(c.b)}} {
			want := c.want
			if _, pipe := in.(onlyReader); pipe && name == "no table" {
				want = media.ErrUnsupported // the table may follow
			}
			if _, err := NewReader(in); !errors.Is(err, want) {
				t.Error(name, err)
			}
		}
	}
	if !errors.Is(ErrTooLarge, media.ErrTooLarge) {
		t.Error("ErrTooLarge")
	}

	// The limits.
	b := file(desc(48000, "aac ", 0, 0, 1024, 2, 0), table([]int{10, 20}, nil, 2, 2048, 0), data(make([]byte, 30)))
	if _, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxHeader: 1}); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	r, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxHeader: -1, MaxPacket: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := r.ReadPacket(); !errors.Is(err, ErrTooLarge) {
			t.Fatal(err)
		}
	}
	if err := r.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	// A small MaxPacket makes small packets of PCM.
	r, err = NewReaderOptions(bytes.NewReader(load(t, "s16.caf")), &ReaderOptions{MaxPacket: 10})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || len(p.Data) != 8 {
		t.Fatal(len(p.Data), err)
	}

	// An error of the input comes through.
	broken := errors.New("broken")
	for _, n := range []int{0, 4, 30, 80} {
		if _, err := NewReader(io.MultiReader(bytes.NewReader(load(t, "s16.caf")[:n]), &failing{broken})); !errors.Is(err, broken) {
			t.Error(n, err)
		}
	}
}

type failing struct{ err error }

func (f *failing) Read([]byte) (int, error) { return 0, f.err }

func make4097() []chunk {
	all := make([]chunk, maxChunks)
	for i := range all {
		all[i] = chunk{"free", nil}
	}
	return all
}

// The data chunk of a file that was not finished has the size -1, and a
// file can begin behind the start of its stream.
func TestUnfinished(t *testing.T) {
	samples := make([]byte, 4*10000+3)
	for i := range samples {
		samples[i] = byte(i * 7)
	}
	b := file(desc(48000, "lpcm", 2, 4, 1, 2, 16))
	b = append(b, "data\xff\xff\xff\xff\xff\xff\xff\xff\x00\x00\x00\x01"...)
	b = append(b, samples...)
	seeking := bytes.NewReader(append([]byte("something"), b...))
	seeking.Seek(9, io.SeekStart)
	for i, in := range []io.Reader{seeking, onlyReader{bytes.NewReader(b)}} {
		r, err := NewReader(in)
		if err != nil {
			t.Fatal(err)
		}
		track := r.Tracks()[0]
		if want := []int64{10000, 0}[i]; track.Duration != want {
			t.Fatal("duration", track.Duration)
		}
		if got := joined(packets(t, r)); !bytes.Equal(got, samples[:40000]) {
			t.Fatal(len(got), "bytes")
		}
	}
}

// A file that was cut off anywhere gives a part of the packets and ends.
func TestTruncated(t *testing.T) {
	for _, name := range []string{"s8.caf", "surround.caf", "mp3.caf", "opus.caf"} {
		for _, b := range [][]byte{load(t, name), tableFirst(load(t, name))} {
			all := joined(packets(t, open(t, b)))
			for n := 0; n < len(b); n += 1 + n/512 {
				for _, in := range []io.Reader{bytes.NewReader(b[:n]), onlyReader{bytes.NewReader(b[:n])}} {
					r, err := NewReader(in)
					if err != nil {
						if !errors.Is(err, ErrFormat) && !errors.Is(err, media.ErrUnsupported) {
							t.Fatal(name, n, err)
						}
						continue
					}
					if got := joined(packets(t, r)); !bytes.HasPrefix(all, got) {
						t.Fatal(name, n, "other packets")
					}
					if _, err := r.ReadPacket(); err != io.EOF {
						t.Fatal(name, n, err)
					}
				}
			}
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range files {
		b := load(f, name)
		f.Add(b[:min(len(b), 600)], int64(5))
		f.Add(tableFirst(b)[:min(len(b), 600)], int64(1000))
	}
	f.Add(file(desc(48000, "aac ", 0, 0, 1024, 2, 0), chunk{"kuki", esds([]byte{0x11, 0x90})}, table([]int{3, 4}, nil, 2, 2000, 100), data(make([]byte, 7))), int64(7))
	f.Add(file(desc(48000, "test", 0, 0, 0, 2, 0), table([]int{3, 4}, []int{5, 6}, 2, 2000, 100), data(make([]byte, 7))), int64(1))
	f.Fuzz(func(t *testing.T, b []byte, to int64) {
		for _, in := range []io.Reader{bytes.NewReader(b), onlyReader{bytes.NewReader(b)}} {
			r, err := NewReader(in)
			if err != nil {
				if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, media.ErrUnsupported) {
					t.Fatal(err)
				}
				continue
			}
			read := func() {
				total := 0
				for range len(b) + 2 {
					p, err := r.ReadPacket()
					if err != nil {
						if err != io.EOF && !errors.Is(err, ErrTooLarge) {
							t.Fatal(err)
						}
						return
					}
					// Each packet with data is a part of the input.
					if total += len(p.Data); total > len(b) {
						t.Fatal("more bytes of packets than of input")
					}
				}
				// Packets of no bytes are as many as the table has.
			}
			read()
			if err := r.Seek(0, time.Duration(to)); err == nil {
				read()
			}
		}
	})
}
