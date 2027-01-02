package flv

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/mp3"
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

func describe(ps []media.Packet, track int, kind string) []string {
	var out []string
	for _, p := range of(ps, track) {
		key := "_"
		if p.Key {
			key = "K"
		}
		out = append(out, fmt.Sprintf("%s %d %d %d %s", kind, p.PTS, p.DTS, len(p.Data), key))
	}
	return out
}

// The packets are those that ffprobe finds.
func TestAgainstFFprobe(t *testing.T) {
	for name, want := range map[string][]string{
		"indexed": {"1 h264 160x120", "2 aac 44100/1"},
		"hevc":    {"1 h265 160x120", "2 aac 48000/1"},
		"old":     {"1 flv1 160x120", "2 mp3 22050/1"},
	} {
		t.Run(name, func(t *testing.T) {
			data := load(t, name+".flv")
			r := open(t, data)
			ps := readAll(t, r)
			var tracks []string
			for _, tr := range r.Tracks() {
				s := fmt.Sprintf("%d %s %d/%d", tr.ID, tr.Codec, tr.SampleRate, tr.Channels)
				if tr.Kind == media.KindVideo {
					s = fmt.Sprintf("%d %s %dx%d", tr.ID, tr.Codec, tr.Width, tr.Height)
				}
				tracks = append(tracks, s)
			}
			slices.Sort(tracks)
			if !slices.Equal(tracks, want) {
				t.Errorf("tracks %q, want %q", tracks, want)
			}
			lines := strings.Split(strings.TrimSpace(string(load(t, name+".txt"))), "\n")
			for track, kind := range map[int]string{1: "video", 2: "audio"} {
				wanted := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return !strings.HasPrefix(l, kind) })
				if got := describe(ps, track, kind); !slices.Equal(got, wanted) {
					t.Errorf("%s: %d packets, want %d\n%q\n%q", kind, len(got), len(wanted), got[:min(3, len(got))], wanted[:min(3, len(wanted))])
				}
			}
			if d := r.Duration(); d < 1900*time.Millisecond || d > 2200*time.Millisecond {
				t.Errorf("Duration %v", d)
			}
			s, err := NewReader(bufio.NewReader(bytes.NewReader(data)))
			if err != nil {
				t.Fatal(err)
			}
			if same := readAll(t, s); len(same) != len(ps) {
				t.Fatalf("%d packets without seeking, %d with", len(same), len(ps))
			}
		})
	}
}

func TestSoundDecodes(t *testing.T) {
	for _, name := range []string{"indexed", "hevc", "old"} {
		r := open(t, load(t, name+".flv"))
		var d audio.Decoder
		var err error
		if name == "old" {
			d, err = mp3.NewTrackReader(r, 2, nil)
		} else {
			d, err = aac.NewTrackReader(r, 2, nil)
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		f := d.Format()
		buf := make([]float32, 4096*f.Channels)
		frames := 0
		for {
			n, err := d.ReadFloat32(buf)
			frames += n / f.Channels
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if s := float64(frames) / float64(f.SampleRate); s < 1.9 || s > 2.2 {
			t.Errorf("%s: %.2f s of sound", name, s)
		}
	}
}

func TestSeek(t *testing.T) {
	for _, name := range []string{"indexed", "hevc", "old"} {
		r := open(t, load(t, name+".flv"))
		if name == "indexed" && len(r.meta.times) < 4 {
			t.Fatal("no list of key frames")
		}
		all := readAll(t, r)
		for _, track := range []int{0, 2} {
			id := max(track, 1)
			for _, at := range []time.Duration{0, 700 * time.Millisecond, 1500 * time.Millisecond, time.Hour, 100 * time.Millisecond, -time.Second} {
				if err := r.Seek(track, at); err != nil {
					t.Fatal(err)
				}
				got := of(readAll(t, r), id)
				whole := of(all, id)
				// The last key packet at or before the time, on the
				// clock of decoding, or else the first.
				want := 0
				for i, p := range whole {
					if p.Key && media.ToDuration(p.DTS, timescale) <= max(at, 0) {
						want = i
					}
				}
				if len(got) == 0 {
					t.Fatalf("%s: Seek(%d, %v): nothing", name, track, at)
				}
				if len(got) != len(whole)-want || got[0].DTS != whole[want].DTS || !bytes.Equal(got[0].Data, whole[want].Data) {
					t.Errorf("%s: Seek(%d, %v): %d packets from %d ms, want %d from %d ms",
						name, track, at, len(got), got[0].DTS, len(whole)-want, whole[want].DTS)
				}
			}
		}
		if err := r.Seek(7, 0); err == nil {
			t.Error("a track that is not there")
		}
	}
}

// A list of key frames that is wrong is not believed.
func TestWrongList(t *testing.T) {
	r := open(t, load(t, "indexed.flv"))
	all := of(readAll(t, r), 1)
	for i := range r.meta.places {
		r.meta.places[i] += 7
	}
	if err := r.Seek(0, time.Second); err != nil {
		t.Fatal(err)
	}
	p := of(readAll(t, r), 1)[0]
	if !p.Key || p.DTS > 1000 || p.DTS < 500 || len(all) == 0 {
		t.Errorf("landed at %d ms, key %v", p.DTS, p.Key)
	}
}

// file writes FLV files for tests that no tool makes on demand.
type file struct{ b []byte }

func newFile(flags byte) *file {
	return &file{[]byte{'F', 'L', 'V', 1, flags, 0, 0, 0, 9, 0, 0, 0, 0}}
}

func (f *file) tag(kind byte, at int64, data ...byte) *file {
	n := len(data)
	f.b = append(f.b, kind, byte(n>>16), byte(n>>8), byte(n), byte(at>>16), byte(at>>8), byte(at), byte(at>>24), 0, 0, 0)
	f.b = binary.BigEndian.AppendUint32(append(f.b, data...), uint32(11+n))
	return f
}

func ex(first byte, fourCC string, body ...byte) []byte {
	return append(append([]byte{first}, fourCC...), body...)
}

// The messages of enhanced RTMP, and the older sound that tools no longer
// write.
func TestMessages(t *testing.T) {
	opus := append([]byte("OpusHead"), 1, 2, 0x38, 1, 0x80, 0xbb, 0, 0, 0, 0, 0)
	for name, c := range map[string]struct {
		tags  *file
		track string
		data  []string
	}{
		"av1": {newFile(1).
			tag(tagVideo, 0, ex(0x90, "av01", 0x81, 0, 0, 0)...).
			tag(tagVideo, 0, ex(0x91, "av01", 'a')...).
			// A note about colors, and a command.
			tag(tagVideo, 20, ex(0x94, "av01", 'x')...).
			tag(tagVideo, 20, 0x57, 0).
			// One with an addition: a part of a millisecond.
			tag(tagVideo, 40, append([]byte{0xa7, 2, 0, 0, 0, 0x01}, "av01b"...)...),
			"1 av1 0/0", []string{"0 a", "40 b"}},
		"h265": {newFile(1).
			tag(tagVideo, 0, ex(0x90, "hvc1", 1, 2)...).
			tag(tagVideo, 0, ex(0x91, "hvc1", 0, 0, 80, 'a')...).
			tag(tagVideo, 40, ex(0xa3, "hvc1", 'b')...),
			"1 h265 0/0", []string{"80 a", "40 b"}},
		"opus": {newFile(4).
			tag(tagAudio, 0, ex(0x90, "Opus", opus...)...).
			tag(tagAudio, 1000, ex(0x91, "Opus", 'a')...),
			"2 opus 48000/2", []string{"0 a"}},
		"ac-3": {newFile(4).
			tag(tagAudio, 0, ex(0x91, "ac-3", 0x0b, 0x77, 0, 0, 0x14, 0x40, 0x43, 'a')...),
			"2 ac3 48000/2", []string{"0 \x0b\x77\x00\x00\x14\x40\x43a"}},
		"pcm": {newFile(4).
			tag(tagAudio, 500, 0x3f, 1, 2, 3, 4).
			tag(tagAudio, 600, 0x3f, 5, 6),
			"2 pcm 44100/2", []string{"0 \x01\x02\x03\x04", "100 \x05\x06"}},
	} {
		r := open(t, c.tags.b)
		tr := r.Tracks()[0]
		if got := fmt.Sprintf("%d %s %d/%d", tr.ID, tr.Codec, tr.SampleRate, tr.Channels); got != c.track {
			t.Errorf("%s: track %s, want %s", name, got, c.track)
		}
		var data []string
		for _, p := range readAll(t, r) {
			data = append(data, fmt.Sprintf("%d %s", p.PTS, p.Data))
		}
		if !slices.Equal(data, c.data) {
			t.Errorf("%s: packets %q, want %q", name, data, c.data)
		}
	}
}

// The two kinds of G.711 have the names that media/wav knows.
func TestG711(t *testing.T) {
	for _, c := range []struct {
		flags, loud byte
		want        float32
	}{{0x72, 0xaa, 32256. / 32768}, {0x82, 0x80, 32124. / 32768}} {
		d := open(t, newFile(4).tag(tagAudio, 0, c.flags, c.loud, c.loud).b)
		r, err := wav.NewTrackReader(d, 0, nil)
		if err != nil {
			t.Errorf("%#x: %v", c.flags, err)
			continue
		}
		b := make([]float32, 8)
		if n, err := r.ReadFloat32(b); n != 2 || b[0] != c.want || r.Format().SampleRate != 8000 {
			t.Errorf("%#x: %v at %d Hz (%v), want %v twice at 8000", c.flags, b[:n], r.Format().SampleRate, err, c.want)
		}
	}
}

func TestEncrypted(t *testing.T) {
	data := load(t, "old.flv")
	r := open(t, data)
	ps := readAll(t, r)
	data[of(ps, 1)[0].Pos] |= 0x20
	_, err := NewReader(bytes.NewReader(data))
	if !errors.Is(err, ErrEncrypted) || !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("%v", err)
	}
}

// Damaged files give what can still be read, and never more than they hold.
func TestDamage(t *testing.T) {
	whole := load(t, "indexed.flv")
	n := len(readAll(t, open(t, whole)))
	rnd := rand.New(rand.NewPCG(3, 4))
	flipped := bytes.Clone(whole)
	for range 20 {
		flipped[2000+rnd.IntN(len(flipped)-2000)] ^= 1 << rnd.IntN(8)
	}
	for name, data := range map[string][]byte{
		"cut short":    whole[:len(whole)*3/4],
		"a part gone":  slices.Concat(whole[:len(whole)/3], whole[len(whole)/3+3000:]),
		"garbage":      slices.Concat(whole[:len(whole)/2], bytes.Repeat([]byte{9, 0, 0}, 1000), whole[len(whole)/2:]),
		"flipped bits": flipped,
	} {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, size := 0, 0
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
			got, size = got+1, size+len(p.Data)
		}
		if got < n/2 || size > len(data) {
			t.Errorf("%s: %d of %d packets, %d bytes", name, got, n, size)
		}
		if d := r.Duration(); d <= 0 || d > time.Hour {
			t.Errorf("%s: Duration %v", name, d)
		}
		if err := r.Seek(0, time.Second); err != nil && name != "flipped bits" {
			t.Errorf("%s: Seek: %v", name, err)
		}
	}
}

func TestMetadataLimits(t *testing.T) {
	deep := append([]byte{2, 0, 10}, "onMetaData"...)
	deep = append(deep, 3, 0, 1, 'a')
	deep = append(deep, bytes.Repeat([]byte{10, 0, 0, 0, 1}, 100000)...)
	huge := append([]byte{2, 0, 10}, "onMetaData"...)
	huge = append(huge, 3, 0, 9)
	huge = append(append(huge, "keyframes"...), 3, 0, 5)
	huge = append(append(huge, "times"...), 10, 0xff, 0xff, 0xff, 0xff)
	nan := binary.BigEndian.AppendUint64(append(append([]byte{2, 0, 10}, "onMetaData"...), 3, 0, 8, 'd', 'u', 'r', 'a', 't', 'i', 'o', 'n', 0), math.Float64bits(math.NaN()))
	for _, b := range [][]byte{deep, huge, nan} {
		f := newFile(1)
		f.tag(tagScript, 0, b...).tag(tagVideo, 0, 0x12, 'a')
		r := open(t, f.b)
		if d := r.Duration(); d < 0 || d > time.Second {
			t.Errorf("Duration %v", d)
		}
	}
}

func TestNotFLV(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("FLV"), []byte("RIFF....AVI ...."), newFile(5).b} {
		if _, err := NewReader(bytes.NewReader(data)); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", data, err)
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"indexed.flv", "hevc.flv", "old.flv"} {
		f.Add(load(f, name)[:16<<10])
	}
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
		if size > len(data) {
			t.Fatalf("%d bytes of packets from %d", size, len(data))
		}
		r.Seek(0, r.Duration()/2)
		r.ReadPacket()
		r.Seek(2, time.Second)
		r.ReadPacket()
	})
}
