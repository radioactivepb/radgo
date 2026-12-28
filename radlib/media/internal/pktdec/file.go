package pktdec

import (
	"bufio"
	"errors"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// Kind is what Sniff finds.
type Kind int

// The kinds of files.
const (
	Unknown Kind = iota
	MP4          // or QuickTime
	CAF
)

// File is an input that starts at offset 0.
type File struct {
	io.Reader
	Seeker bool // Reader is an io.ReadSeeker that can seek
	Head   []byte
	Err    error // of reading Head, but not io.EOF
}

// Input looks at the first bytes of r, up to n. They are read again by
// File.Reader.
func Input(r io.Reader, n int) *File {
	f := &File{Head: make([]byte, n)}
	if rs, ok := r.(io.ReadSeeker); ok {
		if base, err := rs.Seek(0, io.SeekCurrent); err == nil {
			m, err := io.ReadFull(rs, f.Head)
			f.Head = f.Head[:m]
			f.Err = past(err)
			if _, err := rs.Seek(base, io.SeekStart); err != nil && f.Err == nil {
				f.Err = err
			}
			f.Reader, f.Seeker = rs, true
			if base != 0 {
				f.Reader = &shifted{rs, base}
			}
			return f
		}
	}
	b := bufio.NewReaderSize(r, max(n, 4096))
	head, err := b.Peek(n)
	f.Head, f.Err = append(f.Head[:0], head...), past(err)
	f.Reader = struct{ io.Reader }{b}
	return f
}

func past(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil
	}
	return err
}

// Sniff says what kind of file the first bytes belong to.
func Sniff(b []byte) Kind {
	if len(b) >= 8 {
		if string(b[:4]) == "caff" {
			return CAF
		}
		switch string(b[4:8]) {
		case "ftyp", "moov", "mdat", "free", "skip", "wide", "pnot", "styp":
			return MP4
		}
	}
	return Unknown
}

// Container opens a file of a kind.
func (f *File) Container(k Kind) (media.Demuxer, error) {
	switch k {
	case MP4:
		return mp4.NewReader(f.Reader)
	case CAF:
		return caf.NewReader(f.Reader)
	}
	return nil, errors.New("not a known container")
}

// Broken reports whether err says that the container is no valid file, so
// that it is not an error of the input.
func Broken(err error) bool {
	return errors.Is(err, mp4.ErrFormat) || errors.Is(err, caf.ErrFormat) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// Track returns the track with an ID and the codec, or the first one with
// the codec for 0, or nil.
func Track(d media.Demuxer, id int, codec string) *media.Track {
	ts := d.Tracks()
	for i := range ts {
		if t := &ts[i]; t.Codec == codec && (id == 0 || t.ID == id) {
			return t
		}
	}
	return nil
}

// shifted is an input whose start is at base.
type shifted struct {
	rs   io.ReadSeeker
	base int64
}

func (s *shifted) Read(p []byte) (int, error) { return s.rs.Read(p) }

func (s *shifted) Seek(off int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		if off < 0 {
			return 0, errors.New("negative position")
		}
		off += s.base
	}
	n, err := s.rs.Seek(off, whence)
	return n - s.base, err
}
