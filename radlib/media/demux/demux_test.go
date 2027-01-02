package demux_test

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/demux"
)

// files are the containers' own test files.
var files = []struct{ name, format string }{
	{"../mp4/testdata/chapters.mp4", demux.MP4},
	{"../mp4/testdata/chapters.mov", demux.MP4},
	{"../alac/testdata/stereo.m4a", demux.MP4},
	{"../matroska/testdata/chapters.mkv", demux.Matroska},
	{"../alac/testdata/mono24.mka", demux.Matroska},
	{"../flac/testdata/tool.oga", demux.Ogg},
	{"../mpegts/testdata/h264.ts", demux.MPEGTS},
	{"../mpegts/testdata/mpeg2.m2ts", demux.MPEGTS},
	{"../mpegps/testdata/dvd.vob", demux.MPEGPS},
	{"../mpegps/testdata/movie.mpg", demux.MPEGPS},
	{"../flv/testdata/indexed.flv", demux.FLV},
	{"../flv/testdata/old.flv", demux.FLV},
	{"../avi/testdata/mpeg4.avi", demux.AVI},
	{"../avi/testdata/h264.avi", demux.AVI},
	{"../../video/decode/testdata/mjpeg.avi", demux.AVI},
	{"../../video/decode/testdata/mjpeg.mov", demux.MP4},
	{"../../video/decode/testdata/theora.ogv", demux.Ogg},
	{"../../video/decode/testdata/theora.mkv", demux.Matroska},
}

// pipe hides everything but Read.
type pipe struct{ io.Reader }

func read(t testing.TB, r io.Reader) (*demux.File, []media.Packet) {
	t.Helper()
	f, err := demux.Open(r)
	if err != nil {
		t.Fatal(err)
	}
	var all []media.Packet
	var copies [][]byte
	for {
		p, err := f.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
		copies = append(copies, bytes.Clone(p.Data))
	}
	for i, p := range all {
		if !bytes.Equal(p.Data, copies[i]) {
			t.Fatalf("packet %d was changed by a later ReadPacket", i)
		}
	}
	return f, all
}

func TestOpen(t *testing.T) {
	for _, file := range files {
		t.Run(file.name, func(t *testing.T) {
			data, err := os.ReadFile(file.name)
			if err != nil {
				t.Fatal(err)
			}
			f, all := read(t, bytes.NewReader(data))
			if f.Format() != file.format {
				t.Fatalf("Format %q, want %q", f.Format(), file.format)
			}
			if len(f.Tracks()) == 0 || len(all) == 0 || f.Reader() == nil {
				t.Fatalf("%d tracks, %d packets", len(f.Tracks()), len(all))
			}
			if f.Duration() < 500*time.Millisecond || f.Duration() > time.Minute {
				t.Errorf("Duration %v", f.Duration())
			}
			for i, p := range all {
				if p.Pos < 0 || p.Pos >= int64(len(data)) {
					t.Fatalf("packet %d: Pos %d", i, p.Pos)
				}
			}
			// A stream gives the same packets, except that MP4 files with
			// their index at the end cannot be read from one.
			sf, err := demux.Open(pipe{bytes.NewReader(data)})
			if err != nil {
				if file.format != demux.MP4 {
					t.Fatal(err)
				}
			} else {
				n := 0
				for {
					if _, err := sf.ReadPacket(); err == io.EOF {
						break
					} else if err != nil {
						t.Fatal(err)
					}
					n++
				}
				if n != len(all) {
					t.Errorf("stream: %d packets, file %d", n, len(all))
				}
				if err := sf.Seek(0, 0); err == nil {
					t.Error("stream: Seek succeeded")
				}
			}
			// Seek goes to a key packet of the sought track, and that
			// track's next packet is it.
			track := f.Tracks()[0]
			for _, tr := range f.Tracks() {
				if tr.Kind == media.KindVideo {
					track = tr
					break
				}
			}
			for _, at := range []time.Duration{f.Duration() / 2, 0, f.Duration() - 200*time.Millisecond} {
				if err := f.Seek(track.ID, at); err != nil {
					t.Fatalf("Seek(%v): %v", at, err)
				}
				for {
					p, err := f.ReadPacket()
					if err != nil {
						t.Fatalf("Seek(%v): %v", at, err)
					}
					if p.Track != track.ID {
						continue
					}
					if !p.Key || p.Pos < 0 {
						t.Errorf("Seek(%v): key %v, Pos %d", at, p.Key, p.Pos)
					}
					if at > 0 && media.ToDuration(p.PTS, track.Timescale) > at+100*time.Millisecond {
						t.Errorf("Seek(%v): at %v", at, media.ToDuration(p.PTS, track.Timescale))
					}
					break
				}
			}
		})
	}
}

// A file is opened from where the reader is.
func TestOpenFromOffset(t *testing.T) {
	data, err := os.ReadFile("../avi/testdata/h264.avi")
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(append([]byte("before the file"), data...))
	r.Seek(15, io.SeekStart)
	if f, err := demux.Open(r); err != nil || f.Format() != demux.AVI {
		t.Fatal(err)
	}
}

func TestNames(t *testing.T) {
	f, _ := os.Open("../alac/testdata/stereo.m4a")
	defer f.Close()
	d, err := demux.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tr := range d.Tracks() {
		names = append(names, tr.Name)
	}
	if !slices.Equal(names, []string{""}) {
		t.Errorf("names %q", names)
	}
}

func TestUnknown(t *testing.T) {
	for _, data := range []string{"", "x", "fLaC\x00\x00\x00\x22", "RIFF\x00\x00\x00\x00WAVEfmt ", "plain text, G G G G G", string(make([]byte, 4096))} {
		_, err := demux.Open(bytes.NewReader([]byte(data)))
		if !errors.Is(err, demux.ErrUnknown) || !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%q: %v", data[:min(len(data), 20)], err)
		}
	}
}

func FuzzOpen(f *testing.F) {
	for _, file := range files {
		data, err := os.ReadFile(file.name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data[:min(len(data), 8<<10)])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := demux.Open(bytes.NewReader(data))
		if err != nil {
			return
		}
		d.Tracks()
		d.Duration()
		d.Title()
		d.Chapters()
		for range 200 {
			if _, err := d.ReadPacket(); err != nil {
				break
			}
		}
		d.Seek(0, time.Second)
		d.ReadPacket()
	})
}

func TestAttachments(t *testing.T) {
	open := func(name string) *demux.File {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := demux.Open(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := open("../matroska/testdata/styled.mkv")
	if a := f.Attachments(); len(a) != 1 || a[0].Name != "sans-bold.ttf" {
		t.Fatalf("attachments %v", a)
	}
	if b, err := f.ReadAttachment(0); err != nil || int64(len(b)) != f.Attachments()[0].Size {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	f = open("../subtitle/testdata/h265.mp4")
	if _, err := f.ReadAttachment(0); f.Attachments() != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an MP4 file has %v, %v", f.Attachments(), err)
	}
}
