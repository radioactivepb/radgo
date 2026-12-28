package avi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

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

// The files are made by ffmpeg 6.1.1 from its test sources: 3 seconds, ten
// pictures a second with one to begin at every second, and a tone.
var files = []struct {
	name, video, audio string
	frames             int // of sound
	frameLen           int64
}{
	{"mpeg4.avi", "mpeg4", media.CodecMP3, 85, 1152},
	{"h264.avi", media.CodecH264, media.CodecAC3, 63, 1536},
}

// without returns the file as one that was never finished: no index.
func without(data []byte) []byte {
	return data[:bytes.LastIndex(data, []byte("idx1"))]
}

type pipe struct{ io.Reader }

func TestReader(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			data := open(t, f.name)
			for name, in := range map[string]io.Reader{
				"file": bytes.NewReader(data), "stream": pipe{bytes.NewReader(data)}, "no index": bytes.NewReader(without(data)),
			} {
				r, err := NewReader(in)
				if err != nil {
					t.Fatal(name, err)
				}
				tr := r.Tracks()
				if len(tr) != 2 || tr[0].Codec != f.video || tr[1].Codec != f.audio || r.Title != "Test" {
					t.Fatalf("%s: %q %+v", name, r.Title, tr)
				}
				v, a := tr[0], tr[1]
				if v.Width != 32 || v.Height != 32 || v.ID != 1 || a.ID != 2 || a.SampleRate != 32000 || a.Timescale != 32000 || a.Channels != 1 {
					t.Fatalf("%s: %+v", name, tr)
				}
				if f.video == media.CodecH264 && (len(v.CodecPrivate) < 7 || v.CodecPrivate[0] != 1) {
					t.Fatalf("%s: setup %x", name, v.CodecPrivate)
				}
				if d := r.Duration(); d < 3*time.Second || d > 3200*time.Millisecond {
					t.Errorf("%s: duration %v", name, d)
				}
				got := readAll(t, r)
				pictures, sound := got[1], got[2]
				if len(pictures) != 30 || len(sound) != f.frames {
					t.Fatalf("%s: %d pictures, %d frames of sound", name, len(pictures), len(sound))
				}
				for i, p := range pictures {
					// The MPEG-4 file has an empty chunk, a picture
					// that stays twice as long, after the first.
					at := int64(i)
					if i > 0 && f.video == "mpeg4" {
						at++
					}
					if p.PTS != at || p.DTS != p.PTS || p.Key != (i%10 == 0) {
						t.Errorf("%s: picture %d at %d, key %v", name, i, p.PTS, p.Key)
					}
				}
				for i, p := range sound {
					if p.PTS != int64(i)*f.frameLen {
						t.Errorf("%s: sound %d at %d", name, i, p.PTS)
					}
				}
			}
		})
	}
}

func TestSeek(t *testing.T) {
	for _, f := range files {
		data := open(t, f.name)
		for name, file := range map[string][]byte{"index": data, "no index": without(data)} {
			t.Run(f.name+" "+name, func(t *testing.T) {
				r, err := NewReader(bytes.NewReader(file))
				if err != nil {
					t.Fatal(err)
				}
				all := readAll(t, r)
				// The times of the pictures that decoding can begin with.
				key := func(i int) time.Duration { return media.ToDuration(all[1][i].PTS, 10) }
				for _, c := range []struct {
					at   time.Duration
					want int // picture
				}{{-time.Second, 0}, {0, 0}, {key(10) - 1, 0}, {key(10), 10}, {key(20) + 400*time.Millisecond, 20}, {time.Hour, 20}, {key(10) + 500*time.Millisecond, 10}} {
					if err := r.Seek(0, c.at); err != nil {
						t.Fatal(err)
					}
					p, err := r.ReadPacket()
					want := all[1][c.want]
					if err != nil || p.Track != 1 || p.PTS != want.PTS || !bytes.Equal(p.Data, want.Data) || !p.Key {
						t.Errorf("Seek(%v): track %d at %d (%v), want picture %d", c.at, p.Track, p.PTS, err, c.want)
					}
					rest := readAll(t, r)
					if len(rest[1]) != len(all[1])-c.want-1 {
						t.Errorf("Seek(%v): %d pictures follow", c.at, len(rest[1]))
					}
					// The sound goes on at its own time.
					if s := rest[2]; len(s) > 0 && c.want > 0 {
						got := media.ToDuration(s[0].PTS, 32000)
						if d := got - media.ToDuration(p.PTS, r.Tracks()[0].Timescale); d < -200*time.Millisecond || d > 200*time.Millisecond {
							t.Errorf("Seek(%v): sound at %v", c.at, got)
						}
					}
				}
				if err := r.Seek(2, time.Second); err != nil {
					t.Fatal(err)
				}
				p, err := r.ReadPacket()
				at := media.ToDuration(p.PTS, 32000)
				if err != nil || p.Track != 2 || at > time.Second || at < 800*time.Millisecond {
					t.Errorf("seek in sound: track %d at %v (%v)", p.Track, at, err)
				}
				if err := r.Seek(9, 0); err == nil {
					t.Error("no such track")
				}
			})
		}
	}
}

func chunk(id string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	out := append([]byte(id), binary.LittleEndian.AppendUint32(nil, uint32(len(b)))...)
	out = append(out, b...)
	if len(b)&1 != 0 {
		out = append(out, 0)
	}
	return out
}

func le32(v ...uint32) (b []byte) {
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

// openDML builds a file of the kind that goes past 2 GB: a second RIFF part,
// and "ix" chunks that the stream's header names.
func openDML() []byte {
	strh := append([]byte("vidsMJPG"), le32(0, 0, 0, 1, 10, 0, 4, 0, 0, 0, 0, 0)...)
	strf := append(le32(40, 8, 8), make([]byte, 28)...)
	copy(strf[16:], "MJPG")
	pictures := [][]byte{{1, 1}, {2, 2, 2}, {3, 3}, {4}}
	// The offsets are filled in once the places are known.
	indx := append([]byte{4, 0, 0, 0}, le32(2, 0x63643030, 0, 0, 0)...)
	indx = append(indx, make([]byte, 2*16)...)
	head := chunk("LIST", []byte("hdrl"), chunk("LIST", []byte("strl"), chunk("strh", strh), chunk("strf", strf), chunk("indx", indx)))
	var file []byte
	var places []uint64
	for part := range 2 {
		movi := []byte("movi")
		var body []byte
		form := "AVIX"
		if part == 0 {
			form, body = "AVI ", head
		}
		start := len(file) + 12 + len(body) + 8 // of "movi"
		var entries []byte
		for _, p := range pictures[2*part : 2*part+2] {
			entries = append(entries, le32(uint32(len(movi)+8), uint32(len(p)))...)
			movi = append(movi, chunk("00dc", p)...)
		}
		places = append(places, uint64(start+len(movi)))
		ix := append([]byte{2, 0, 0, 1}, le32(2)...)
		ix = append(append(ix, "00dc"...), binary.LittleEndian.AppendUint64(nil, uint64(start))...)
		ix = append(append(ix, 0, 0, 0, 0), entries...)
		movi = append(movi, chunk("ix00", ix)...)
		body = append(body, chunk("LIST", movi)...)
		file = append(file, chunk("RIFF", []byte(form), body)...)
	}
	at := bytes.Index(file, []byte("indx")) + 8 + 24
	for i, p := range places {
		binary.LittleEndian.PutUint64(file[at+16*i:], p)
	}
	return file
}

func TestOpenDML(t *testing.T) {
	data := openDML()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !r.indexed || len(r.streams[0].index) != 4 {
		t.Fatalf("the index was not read: %+v", r.streams[0].index)
	}
	got := readAll(t, r)[1]
	if len(got) != 4 || got[3].PTS != 3 || got[3].Data[0] != 4 {
		t.Fatalf("%+v", got)
	}
	if err := r.Seek(0, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || p.PTS != 2 || p.Data[0] != 3 {
		t.Fatal(p, err)
	}
	// A stream reads on into the second part.
	s, err := NewReader(pipe{bytes.NewReader(data)})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(readAll(t, s)[1]); n != 4 {
		t.Error(n, "pictures")
	}
}

func TestLimitsAndDamage(t *testing.T) {
	data := open(t, "mpeg4.avi")
	for _, o := range []ReaderOptions{{MaxChunks: 10}, {MaxHeader: 100}} {
		if _, err := NewReaderOptions(bytes.NewReader(data), &o); !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxPacket: 100})
	for err == nil {
		_, err = r.ReadPacket()
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}
	for _, cut := range []int{len(data) / 2, len(data)/2 + 1, len(data) - 3} {
		r, err := NewReader(bytes.NewReader(data[:cut]))
		if err != nil {
			t.Fatal(err)
		}
		if n := len(readAll(t, r)[1]); n < 5 {
			t.Errorf("cut at %d: %d pictures", cut, n)
		}
		if err := r.Seek(0, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range [][]byte{nil, []byte("RIFF\x04\x00\x00\x00WAVE"), data[:100], []byte("RIFF\x04\x00\x00\x00AVI ")} {
		if _, err := NewReader(bytes.NewReader(bad)); err == nil {
			t.Errorf("%d bytes opened", len(bad))
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, c := range files {
		f.Add(open(f, c.name)[:12<<10])
	}
	f.Add(openDML())
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxHeader: 1 << 20, MaxPacket: 1 << 20, MaxChunks: 1 << 12})
		if err != nil {
			return
		}
		r.Duration()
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

// TestIndexNamedAgainAndAgain: a list of index chunks that all are the same
// one doesn't have it read without end.
func TestIndexNamedAgainAndAgain(t *testing.T) {
	const n = 8000
	strh := append([]byte("vidsMJPG"), le32(0, 0, 0, 1, 10, 0, 1, 0, 0, 0, 0, 0)...)
	strf := append(le32(40, 8, 8), make([]byte, 28)...)
	copy(strf[16:], "MJPG")
	indx := append([]byte{4, 0, 0, 0}, le32(n, 0x63643030, 0, 0, 0)...)
	indx = append(indx, make([]byte, n*16)...)
	head := chunk("LIST", []byte("hdrl"), chunk("LIST", []byte("strl"), chunk("strh", strh), chunk("strf", strf), chunk("indx", indx)))
	ix := append(append([]byte{2, 0, 0, 1}, le32(0)...), "00dc"...)
	ix = append(ix, make([]byte, 12)...)
	file := chunk("RIFF", []byte("AVI "), head, chunk("LIST", []byte("movi"), chunk("00dc", []byte{1, 1}), chunk("ix00", ix)))
	place := uint64(bytes.Index(file, []byte("ix00")))
	at := bytes.Index(file, []byte("indx")) + 8 + 24
	for i := range n {
		binary.LittleEndian.PutUint64(file[at+16*i:], place)
	}
	if _, err := NewReaderOptions(bytes.NewReader(file), &ReaderOptions{MaxChunks: 16}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("error %v, want ErrTooLarge", err)
	}
}
