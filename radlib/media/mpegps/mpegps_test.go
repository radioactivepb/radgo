package mpegps

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ac3"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/mp3"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

func load(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(t testing.TB, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func readAll(t testing.TB, r *Reader) []media.Packet {
	t.Helper()
	var out []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
}

func of(ps []media.Packet, track int) []media.Packet {
	var out []media.Packet
	for _, p := range ps {
		if p.Track == track {
			out = append(out, p)
		}
	}
	return out
}

// unknown is a time that ffprobe does not tell.
const unknown = -1 << 62

// expected reads what testdata/gen.sh noted of a file.
func expected(t *testing.T, name string) (hashes map[int]string, times [][2]int64) {
	hashes = map[int]string{}
	sc := bufio.NewScanner(bytes.NewReader(load(t, name)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if f[0] == "time" {
			pts, err := strconv.ParseInt(f[1], 10, 64)
			if err != nil {
				pts = unknown
			}
			dts, _ := strconv.ParseInt(f[2], 10, 64)
			times = append(times, [2]int64{pts, dts})
			continue
		}
		id, err := strconv.ParseInt(f[0], 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		hashes[int(id)] = f[1]
	}
	return hashes, times
}

func checkTimes(t *testing.T, ps []media.Packet, want [][2]int64) {
	t.Helper()
	video := of(ps, 0xe0)
	if len(video) != len(want) {
		t.Fatalf("%d pictures, want %d", len(video), len(want))
	}
	for i, p := range video {
		if want[i][0] != unknown && p.PTS != want[i][0] || p.DTS != want[i][1] {
			t.Errorf("picture %d: times %d %d, want %d %d", i, p.PTS, p.DTS, want[i][0], want[i][1])
		}
	}
}

// The streams hold the bytes that ffmpeg takes out of the same file, and the
// pictures have ffprobe's times.
func TestAgainstFFmpeg(t *testing.T) {
	for _, c := range []struct {
		name   string
		tracks []string
	}{
		{"dvd", []string{"e0 mpeg2 160x120 as 213", "bd80 ac3 48000/2", "bda0 pcm 48000/1", "bd20 vobsub 160x120"}},
		{"movie", []string{"e0 mpeg1 160x120", "c0 mp2 44100/1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := load(t, c.name+map[string]string{"dvd": ".vob", "movie": ".mpg"}[c.name])
			r := open(t, data)
			ps := readAll(t, r)
			var tracks []string
			for _, tr := range r.Tracks() {
				s := fmt.Sprintf("%x %s", tr.ID, tr.Codec)
				switch tr.Kind {
				case media.KindAudio:
					s += fmt.Sprintf(" %d/%d", tr.SampleRate, tr.Channels)
				default:
					s += fmt.Sprintf(" %dx%d", tr.Width, tr.Height)
					if tr.DisplayWidth != 0 {
						s += fmt.Sprintf(" as %d", tr.DisplayWidth)
					}
				}
				tracks = append(tracks, s)
			}
			if !slices.Equal(tracks, c.tracks) {
				t.Errorf("tracks %q, want %q", tracks, c.tracks)
			}
			hashes, times := expected(t, c.name+".txt")
			for id, want := range hashes {
				var all []byte
				for _, p := range of(ps, id) {
					all = append(all, p.Data...)
				}
				if got := fmt.Sprintf("%x", sha256.Sum256(all)); got != want {
					t.Errorf("stream %x: %d bytes that are not ffmpeg's", id, len(all))
				}
			}
			checkTimes(t, ps, times)
			if d := r.Duration(); d < 1900*time.Millisecond || d > 2200*time.Millisecond {
				t.Errorf("Duration %v", d)
			}
			// A reader that cannot seek gets the same.
			s, err := NewReader(bufio.NewReader(bytes.NewReader(data)))
			if err != nil {
				t.Fatal(err)
			}
			same := readAll(t, s)
			if len(same) != len(ps) {
				t.Fatalf("%d packets without seeking, %d with", len(same), len(ps))
			}
			for i, p := range same {
				if p.Track != ps[i].Track || p.PTS != ps[i].PTS || !bytes.Equal(p.Data, ps[i].Data) {
					t.Fatalf("packet %d differs without seeking", i)
				}
			}
		})
	}
}

// Real discs give a time to few pictures. Taking all but those of the key
// pictures away changes nothing.
func TestSparseTimes(t *testing.T) {
	for name, times := range map[string]string{"dvd.vob": "dvd.txt", "movie.mpg": "movie.txt"} {
		data := load(t, name)
		taken := 0
		for at := 0; ; at += 4 {
			i := bytes.Index(data[at:], []byte{0, 0, 1, 0xe0})
			if i < 0 {
				break
			}
			at += i
			b := data[at : at+6+int(binary.BigEndian.Uint16(data[at+4:]))]
			p, ok := parse(b)
			if !ok || !p.timed || bytes.Contains(p.data, []byte{0, 0, 1, 0xb3}) {
				continue
			}
			taken++
			if b[6]&0xc0 == 0x80 {
				for k := range b[8] {
					b[9+k] = 0xff
				}
				b[7] &^= 0xc0
				continue
			}
			from := 6
			for b[from] == 0xff || b[from]&0xc0 == 0x40 {
				from += 1 + int(b[from]>>6&1&^(b[from]>>7))
			}
			n := 5
			if b[from]&0xf0 == 0x30 {
				n = 10
			}
			for k := range n - 1 {
				b[from+k] = 0xff
			}
			b[from+n-1] = 0x0f
		}
		if taken < 20 {
			t.Fatalf("%s: only %d times taken away", name, taken)
		}
		_, want := expected(t, times)
		checkTimes(t, readAll(t, open(t, data)), want)
	}
}

func TestSubtitles(t *testing.T) {
	r := open(t, load(t, "dvd.vob"))
	var track media.Track
	for _, tr := range r.Tracks() {
		if tr.Codec == media.CodecVobSub {
			track = tr
		}
	}
	dec, err := subtitle.NewPictureDecoder(track)
	if err != nil {
		t.Fatal(err)
	}
	var screens []subtitle.Screen
	for _, p := range of(readAll(t, r), track.ID) {
		s, err := dec.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		screens = append(screens, s...)
	}
	if len(screens) == 0 {
		t.Fatal("no subtitle pictures")
	}
	for _, s := range screens {
		if s.Width != 160 || s.Height != 120 {
			t.Errorf("canvas %dx%d", s.Width, s.Height)
		}
		for _, p := range s.Pictures {
			drawn := 0
			for i := 3; i < len(p.Image.Pix); i += 4 {
				if p.Image.Pix[i] != 0 {
					drawn++
				}
			}
			if drawn == 0 {
				t.Errorf("an empty picture at %v", s.Start)
			}
		}
	}
}

// mux writes a program stream for tests that no tool makes on demand.
type mux struct{ b []byte }

func (m *mux) pack() {
	m.b = append(m.b, 0, 0, 1, 0xba, 0x44, 0, 4, 0, 4, 1, 1, 0x89, 0xc3, 0xf8)
}

func stampBytes(mark byte, ts int64) []byte {
	return []byte{mark<<4 | byte(ts>>29&0x0e) | 1, byte(ts >> 22), byte(ts>>14) | 1, byte(ts >> 7), byte(ts<<1) | 1}
}

// pes writes one packet; pts < 0 leaves the time out.
func (m *mux) pes(id byte, pts int64, data []byte) {
	h := []byte{0x80, 0, 0}
	if pts >= 0 {
		h = append([]byte{0x80, 0x80, 5}, stampBytes(2, pts%wrap)...)
	}
	m.b = append(m.b, 0, 0, 1, id, byte((len(h)+len(data))>>8), byte(len(h)+len(data)))
	m.b = append(append(m.b, h...), data...)
}

// mpegAudio is a frame of MPEG-1 layer 2 at 48 kHz and 128 kbit/s: 384
// bytes that last 2160 ticks.
func mpegAudio(n int) []byte {
	b := make([]byte, 384)
	copy(b, []byte{0xff, 0xfd, 0x84, 0x00})
	binary.BigEndian.PutUint32(b[8:], uint32(n))
	return b
}

// picture is a 25 Hz picture of 3600 bytes, with headers before every
// twelfth.
func picture(n int) []byte {
	var b []byte
	kind := byte(2)
	if n%12 == 0 {
		b = append(b, 0, 0, 1, 0xb3, 0x14, 0x00, 0xf0, 0x13, 0xff, 0xff, 0xe0, 0x18, 0, 0, 1, 0xb8, 0, 8, 0, 0)
		kind = 1
	}
	b = append(b, 0, 0, 1, 0x00, 0, kind<<3, 0xff, 0xf8, 0, 0, 1, 1)
	b = binary.BigEndian.AppendUint32(b, uint32(n)|0x80000000)
	return append(b, bytes.Repeat([]byte{0x55}, 3600-len(b))...)
}

// long is 40 seconds of video and sound whose times start just before they
// start over.
func long() []byte {
	var m mux
	const start = wrap - 10*clock
	sound := 0
	for n := range 1000 {
		m.pack()
		v := picture(n)
		m.pes(0xe0, start+int64(n)*3600, v[:2000])
		m.pes(0xe0, -1, v[2000:])
		for ; int64(sound)*2160 < int64(n+1)*3600; sound++ {
			m.pes(0xc0, start+int64(sound)*2160, mpegAudio(sound))
		}
	}
	return m.b
}

func TestSeek(t *testing.T) {
	data := long()
	r := open(t, data)
	all := readAll(t, r)
	if n := len(of(all, 0xe0)); n != 1000 {
		t.Fatalf("%d pictures", n)
	}
	if d := r.Duration(); d < 40*time.Second-50*time.Millisecond || d > 40*time.Second+50*time.Millisecond {
		t.Fatalf("Duration %v", d)
	}
	for _, track := range []int{0, 0xc0} {
		id := max(track, 0xe0)
		if track == 0xc0 {
			id = 0xc0
		}
		for _, at := range []time.Duration{0, time.Second, 9990 * time.Millisecond, 10 * time.Second, 25 * time.Second, 39 * time.Second, time.Minute, 500 * time.Millisecond, -time.Second} {
			if err := r.Seek(track, at); err != nil {
				t.Fatal(err)
			}
			got := readAll(t, r)
			first := of(got, id)
			if len(first) == 0 {
				t.Fatalf("Seek(%x, %v): nothing", id, at)
			}
			p := first[0]
			when := media.ToDuration(p.PTS, clock)
			// The last key picture, or the last frame of sound.
			step := 480 * time.Millisecond
			if id == 0xc0 {
				step = 24 * time.Millisecond
			}
			end := min(max(at, 0), media.ToDuration(of(all, id)[len(of(all, id))-1].PTS, clock))
			if !p.Key || when > end+time.Millisecond || when < end-step-time.Millisecond {
				t.Errorf("Seek(%x, %v): begins at %v (key %v)", id, at, when, p.Key)
			}
			// What follows is what follows in the file.
			whole := of(all, id)
			i := slices.IndexFunc(whole, func(q media.Packet) bool { return q.PTS == p.PTS })
			if i < 0 || len(whole)-i != len(first) || !bytes.Equal(whole[i].Data, p.Data) {
				t.Errorf("Seek(%x, %v): %d packets from %v, want %d", id, at, len(first), when, len(whole)-i)
			}
		}
	}
	if err := r.Seek(99, 0); err == nil {
		t.Error("a track that is not there")
	}
}

func TestEncrypted(t *testing.T) {
	data := long()
	i := bytes.Index(data, []byte{0, 0, 1, 0xe0})
	data[i+6] |= 0x10
	_, err := NewReader(bytes.NewReader(data))
	if !errors.Is(err, ErrEncrypted) || !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("%v", err)
	}
	// Scrambled further on: the packets before come, then the error.
	data = long()
	i = bytes.Index(data[len(data)/2:], []byte{0, 0, 1, 0xc0}) + len(data)/2
	data[i+6] |= 0x10
	r := open(t, data)
	n := 0
	for {
		_, err := r.ReadPacket()
		if err != nil {
			if !errors.Is(err, ErrEncrypted) || n < 500 {
				t.Fatalf("%v after %d packets", err, n)
			}
			return
		}
		n++
	}
}

// Sound that the header of the private stream describes: 20 and 24 bit
// samples are stored apart from their low bits.
func TestPCM(t *testing.T) {
	for _, c := range []struct {
		quant    byte
		channels int
		in, out  []byte
	}{
		{0, 2, []byte{1, 2, 3, 4}, []byte{1, 2, 3, 4}},
		{1, 2, []byte{1, 2, 3, 4, 5, 6, 7, 8, 0xab, 0xcd}, []byte{1, 2, 0xa0, 3, 4, 0xb0, 5, 6, 0xc0, 7, 8, 0xd0}},
		{2, 2, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, []byte{1, 2, 9, 3, 4, 10, 5, 6, 11, 7, 8, 12}},
		{2, 1, []byte{1, 2, 3, 4, 5, 6}, []byte{1, 2, 5, 3, 4, 6}},
		{1, 1, []byte{1, 2, 3, 4, 0xab}, []byte{1, 2, 0xa0, 3, 4, 0xb0}},
	} {
		var m mux
		// Cut in the middle of a group.
		for i, part := range [][]byte{c.in[:3], c.in[3:]} {
			header := []byte{0xa0, 1, 0, 4, 0, c.quant<<6 | byte(c.channels-1), 0x80}
			m.pack()
			m.pes(0xbd, int64(i)*900, append(header, part...))
		}
		r := open(t, m.b)
		var got []byte
		for _, p := range readAll(t, r) {
			got = append(got, p.Data...)
		}
		if !bytes.Equal(got, c.out) {
			t.Errorf("quant %d, %d channels: % x, want % x", c.quant, c.channels, got, c.out)
		}
		bits := 16
		if c.quant > 0 {
			bits = 24
		}
		if tr := r.Tracks()[0]; tr.PCM.BitsPerSample != bits || !tr.PCM.BigEndian || tr.SampleRate != 48000 || tr.Channels != c.channels {
			t.Errorf("%+v", tr)
		}
	}
}

// Damaged files give what can still be read, and never more than they hold.
func TestDamage(t *testing.T) {
	whole := long()
	rnd := rand.New(rand.NewPCG(1, 2))
	damaged := map[string][]byte{
		"a late start": whole[12345:],
		"cut short":    whole[:len(whole)*3/4+7],
		"a part gone":  slices.Concat(whole[:len(whole)/3], whole[len(whole)/3+100000:]),
		"garbage":      slices.Concat(whole[:len(whole)/3], bytes.Repeat([]byte{0, 0, 1, 0xff, 0xff}, 5000), whole[len(whole)/3:]),
		"joined":       slices.Concat(whole, whole),
	}
	flipped := bytes.Clone(whole)
	for range 300 {
		flipped[rnd.IntN(len(flipped))] ^= 1 << rnd.IntN(8)
	}
	damaged["flipped bits"] = flipped
	for name, data := range damaged {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		n, size := 0, 0
		for errs := 0; errs < 10; {
			p, err := r.ReadPacket()
			if err == io.EOF {
				break
			}
			if errors.Is(err, ErrEncrypted) {
				break // a flipped bit can say so
			}
			if err != nil {
				errs++
				continue
			}
			n, size = n+1, size+len(p.Data)
		}
		if n < 1500 || size > len(data) {
			t.Errorf("%s: %d packets of %d bytes from %d", name, n, size, len(data))
		}
		for _, at := range []time.Duration{0, 5 * time.Second, 30 * time.Second} {
			if err := r.Seek(0, at); err != nil && name != "flipped bits" {
				t.Errorf("%s: Seek: %v", name, err)
			}
			r.ReadPacket()
		}
	}
}

func TestNotAStream(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("hello"), make([]byte, 1<<20), {0, 0, 1, 0xba}} {
		if _, err := NewReader(bytes.NewReader(data)); !errors.Is(err, ErrFormat) {
			t.Errorf("%d bytes: %v", len(data), err)
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"dvd.vob", "movie.mpg"} {
		f.Add(load(f, name)[:40<<10])
	}
	var m mux
	m.pack()
	m.pes(0xbd, 0, []byte{0xa0, 1, 0, 4, 0, 0x81, 0x80, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	m.pes(0xbd, 0, []byte{0x20, 0, 8, 1, 2, 3, 4, 5, 6})
	m.pes(0xe0, 0, picture(0)[:100])
	f.Add(m.b)
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxPacket: 1 << 20})
		if err != nil {
			return
		}
		size := 0
		for range 10000 {
			p, err := r.ReadPacket()
			if err == io.EOF || errors.Is(err, ErrEncrypted) {
				break
			}
			size += len(p.Data)
		}
		if size > 2*len(data) {
			t.Fatalf("%d bytes of packets from %d", size, len(data))
		}
		r.Seek(0, r.Duration()/2)
		r.ReadPacket()
	})
}

// The sound of each kind decodes.
func TestSoundDecodes(t *testing.T) {
	for name, track := range map[string]int{"dvd.vob": 0xbd80, "movie.mpg": 0xc0, "dvd.vob ": 0xbda0} {
		r := open(t, load(t, strings.TrimSpace(name)))
		var d audio.Decoder
		var err error
		switch track {
		case 0xbd80:
			d, err = ac3.NewTrackReader(r, track, nil)
		case 0xc0:
			d, err = mp3.NewTrackReader(r, track, nil)
		default:
			d, err = wav.NewTrackReader(r, track, nil)
		}
		if err != nil {
			t.Fatalf("%x: %v", track, err)
		}
		f := d.Format()
		buf := make([]float32, 4096*f.Channels)
		frames, peak := 0, float32(0)
		for {
			n, err := d.ReadFloat32(buf)
			for _, v := range buf[:n] {
				peak = max(peak, v, -v)
			}
			frames += n / f.Channels
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%x: %v", track, err)
			}
		}
		if s := float64(frames) / float64(f.SampleRate); s < 1.9 || s > 2.1 || peak < 0.05 || peak > 0.5 {
			t.Errorf("%x: %.2f s of sound, loudest %.2f", track, s, peak)
		}
	}
}
