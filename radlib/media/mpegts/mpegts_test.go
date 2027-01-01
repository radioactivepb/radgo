package mpegts

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// The files are made by ffmpeg 6.1.1 from its test sources: 4 seconds, ten
// pictures a second with one to begin at every second, and a tone.
func open(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readAll(t *testing.T, r *Reader) map[int][]media.Packet {
	t.Helper()
	out := map[int][]media.Packet{}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out[p.Track] = append(out[p.Track], p)
	}
}

var files = []struct {
	name         string
	video, audio string
	frames       int // of sound
	frameLen     int64
}{
	{"h264.ts", media.CodecH264, media.CodecAAC, 126, 2880},
	{"mpeg2.m2ts", media.CodecMPEG2, media.CodecAC3, 84, 4320},
	{"mpeg4.ts", media.CodecMPEG4, media.CodecAC3, 84, 4320},
}

func TestReader(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			data := open(t, f.name)
			for _, seekable := range []bool{true, false} {
				var in io.Reader = bytes.NewReader(data)
				if !seekable {
					in = &pieces{data: data}
				}
				r, err := NewReader(in)
				if err != nil {
					t.Fatal(err)
				}
				tr := r.Tracks()
				if len(tr) != 2 || tr[0].Codec != f.video || tr[1].Codec != f.audio {
					t.Fatalf("tracks %+v", tr)
				}
				v, a := tr[0], tr[1]
				if f.video != media.CodecMPEG4 && (v.Width != 32 || v.Height != 32) || v.Timescale != 90000 || !v.Default || a.SampleRate != 32000 || a.Channels != 1 || !a.Default {
					t.Fatalf("tracks %+v", tr)
				}
				if f.video == media.CodecH264 && (len(v.CodecPrivate) < 7 || v.CodecPrivate[0] != 1 || a.Language != "eng" || len(a.CodecPrivate) != 2) {
					t.Fatalf("setup %x %x %q", v.CodecPrivate, a.CodecPrivate, a.Language)
				}
				if d := r.Duration(); seekable && (d < 4*time.Second || d > 4200*time.Millisecond) || !seekable && d != 0 {
					t.Errorf("duration %v", d)
				}
				got := readAll(t, r)
				pictures, sound := got[v.ID], got[a.ID]
				if len(pictures) != 40 || len(sound) != f.frames {
					t.Fatalf("%d pictures, %d frames of sound", len(pictures), len(sound))
				}
				for i, p := range pictures {
					if p.DTS-pictures[0].DTS != int64(i)*9000 || p.Key != (i%10 == 0) {
						t.Errorf("picture %d: dts %d key %v", i, p.DTS, p.Key)
					}
					if f.video == media.CodecH264 && (len(p.Data) < 4 || int(p.Data[0])<<24|int(p.Data[1])<<16|int(p.Data[2])<<8|int(p.Data[3]) > len(p.Data)-4) {
						t.Errorf("picture %d has no lengths", i)
					}
				}
				for i, p := range sound {
					if p.PTS-sound[0].PTS != int64(i)*f.frameLen || p.Duration != f.frameLen || p.Pos < 0 {
						t.Errorf("sound %d: %+v", i, p.PTS)
					}
				}
			}
		})
	}
}

// pieces is a stream that gives a few bytes at a time.
type pieces struct{ data []byte }

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.data) == 0 {
		return 0, io.EOF
	}
	n := copy(b[:min(len(b), 100)], p.data)
	p.data = p.data[n:]
	return n, nil
}

func TestSeek(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			r, err := NewReader(bytes.NewReader(open(t, f.name)))
			if err != nil {
				t.Fatal(err)
			}
			video, audio := r.Tracks()[0].ID, r.Tracks()[1].ID
			all := readAll(t, r)
			first := all[video][0].PTS
			check := func(track int, at time.Duration, want media.Packet) {
				t.Helper()
				if err := r.Seek(track, at); err != nil {
					t.Fatal(err)
				}
				p, err := r.ReadPacket()
				if err != nil {
					t.Fatal(err)
				}
				if p.Track != want.Track || p.PTS != want.PTS || !bytes.Equal(p.Data, want.Data) {
					t.Errorf("Seek(%d, %v): track %d at %d, want track %d at %d", track, at, p.Track, p.PTS, want.Track, want.PTS)
				}
				// Nothing of the track is left out after it.
				rest := readAll(t, r)
				n := 0
				for _, q := range all[want.Track] {
					if q.PTS > want.PTS {
						n++
					}
				}
				if len(rest[want.Track]) != n {
					t.Errorf("Seek(%d, %v): %d packets follow, want %d", track, at, len(rest[want.Track]), n)
				}
			}
			// The pictures that decoding can begin with are a second apart.
			for i := range 4 {
				key := all[video][i*10]
				at := media.ToDuration(key.PTS, 90000)
				check(0, at+time.Millisecond, key)
				check(video, at+900*time.Millisecond, key)
				if i > 0 {
					check(0, at-10*time.Millisecond, all[video][i*10-10])
				}
			}
			check(0, -time.Second, all[video][0])
			check(0, 0, all[video][0])
			check(0, time.Hour, all[video][30])
			sound := all[audio]
			i := 0
			for i+1 < len(sound) && sound[i+1].PTS <= first+2*90000 {
				i++
			}
			// The sound frame at or before the time, or with several frames
			// in a PES packet the first of those.
			if err := r.Seek(audio, media.ToDuration(first+2*90000, 90000)); err != nil {
				t.Fatal(err)
			}
			p, err := r.ReadPacket()
			if err != nil || p.Track != audio || p.PTS > sound[i].PTS || sound[i].PTS-p.PTS > 90000 {
				t.Errorf("seek in sound: track %d at %d, want at %d (%v)", p.Track, p.PTS, sound[i].PTS, err)
			}
			if err := r.Seek(12345, 0); err == nil {
				t.Error("no such track")
			}
		})
	}
	r, err := NewReader(&pieces{data: open(t, "h264.ts")})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Seek(0, 0); err == nil {
		t.Error("Seek of a stream")
	}
}

// Cut and damaged streams give what they have.
func TestDamage(t *testing.T) {
	data := open(t, "h264.ts")
	cases := map[string][]byte{
		"starts inside a packet": data[77:],
		"cut":                    data[:len(data)*2/3+55],
		"a piece is missing":     append(append([]byte(nil), data[:20*188]...), data[30*188+91:]...),
		"noise":                  append(append(append([]byte(nil), data[:100*188]...), bytes.Repeat([]byte{0x47, 1, 0}, 1000)...), data[100*188:]...),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r, err := NewReader(bytes.NewReader(c))
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, l := range readAll(t, r) {
				n += len(l)
			}
			if n < 50 {
				t.Errorf("%d packets", n)
			}
			if err := r.Seek(0, 2*time.Second); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ReadPacket(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, bad := range [][]byte{nil, []byte("not a transport stream"), bytes.Repeat([]byte{0x47}, 4000), data[:188]} {
		if _, err := NewReader(bytes.NewReader(bad)); err == nil {
			t.Errorf("%d bytes opened", len(bad))
		}
	}
	_, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{Program: 7})
	if !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
	// A packet over the limit.
	r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxPacket: 200})
	if err == nil {
		for err == nil {
			_, err = r.ReadPacket()
		}
	}
	if !errors.Is(err, media.ErrTooLarge) {
		t.Error(err)
	}
}

func FuzzReader(f *testing.F) {
	for _, c := range files {
		data := open(f, c.name)
		// Short seeds: the tables and the first packets.
		f.Add(data[:min(len(data), 60*192)])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{Probe: 1 << 20, MaxPacket: 1 << 20})
		if err != nil {
			return
		}
		for range 200 {
			if _, err := r.ReadPacket(); err != nil {
				break
			}
		}
		if r.Seek(0, time.Second) == nil {
			r.ReadPacket()
		}
	})
}
