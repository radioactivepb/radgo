// Package demux opens a video or sound file without knowing what kind of
// file it is: MP4 and QuickTime, Matroska and WebM, Ogg, MPEG transport
// streams, MPEG program streams (.mpg, .vob), FLV and AVI. The kind is found
// from the file's first bytes, not from its name.
//
//	f, err := demux.Open(file)
//	if err != nil { … }
//	for _, t := range f.Tracks() { … }
//	for {
//		p, err := f.ReadPacket()
//		if err == io.EOF { break }
//		…
//	}
//
// A File is a media.Demuxer and a media.Seeker over the reader of the file's
// container, which Reader returns for what only that container has.
//
// Given an io.ReadSeeker, such as an *os.File, the file is read as its
// packets are asked for, every packet says where in the file it is (Pos) and
// Seek works. Given a reader that cannot seek, such as a network stream, the
// packets come in file order; an MP4 file must then have its index before
// its data. An io.ReaderAt of a known size is read through
// io.NewSectionReader. A packet's Data stays good after the next ReadPacket.
//
// A file on a web server is opened through net/download's Reader, which
// asks for the parts that are read, so that Seek works without the whole
// file. A read-ahead keeps playback from waiting at every block:
//
//	r, err := download.NewReader(ctx, url, &download.ReaderOptions{ReadAhead: 6})
//	if err != nil { … } // download.ErrNoRange: open the response's body instead
//	defer r.Close()
//	f, err := demux.Open(r)
//
// Sound files that are one stream and no container (MP3, FLAC, WAV, AIFF,
// CAF, AAC with ADTS headers) are not opened here: their decoder packages
// read them.
//
// # Status
//
// Experimental: new in 1.3.
package demux

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/avi"
	"git.radon.win/radon/radgo/radlib/media/flv"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/mpegps"
	"git.radon.win/radon/radgo/radlib/media/mpegts"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// The kinds of file, as File.Format names them.
const (
	MP4      = "mp4"      // MP4, QuickTime and their relatives, fragmented or not
	Matroska = "matroska" // Matroska and WebM
	Ogg      = "ogg"
	MPEGTS   = "mpegts"
	MPEGPS   = "mpegps"
	AVI      = "avi"
	FLV      = "flv"
)

// ErrUnknown is returned for a file that is none of the kinds that can be
// opened. It matches media.ErrUnsupported through errors.Is.
var ErrUnknown = errs.Kind("demux: not a container that can be read", media.ErrUnsupported)

// reader is what every container's reader is.
type reader interface {
	media.Demuxer
	media.Seeker
}

// File is an opened video or sound file.
type File struct {
	r        reader
	format   string
	tracks   []media.Track
	title    string
	chapters []media.Chapter
	duration time.Duration
	attached *matroska.Reader // nil if the kind of file has no attachments
}

var (
	_ media.Demuxer = (*File)(nil)
	_ media.Seeker  = (*File)(nil)
)

// headSize is what is read to tell the kinds apart: enough for a few
// transport packets.
const headSize = 2048

// Open reads the headers of the file that begins where r is. The limits on
// what a file may take are those of its container's reader.
func Open(r io.Reader) (*File, error) {
	head := make([]byte, headSize)
	start := int64(-1)
	rs, _ := r.(io.ReadSeeker)
	if rs != nil {
		// A pipe has a Seek method that fails.
		if at, err := rs.Seek(0, io.SeekCurrent); err == nil {
			start = at
		}
	}
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("demux: %w", err)
	}
	head = head[:n]
	format := sniff(head)
	if format == "" {
		return nil, ErrUnknown
	}
	if start >= 0 {
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return nil, fmt.Errorf("demux: %w", err)
		}
	} else {
		// Hide any Seek method: what was read is no longer in r.
		r = io.MultiReader(bytes.NewReader(head), r)
	}
	f := &File{format: format}
	switch format {
	case MP4:
		d, err := mp4.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.title, f.chapters, f.duration = d, d.Title, d.Chapters(), d.Duration()
		f.tracks = slices.Clone(d.Tracks())
		for i := range f.tracks {
			if generic(f.tracks[i].Name) {
				f.tracks[i].Name = ""
			}
		}
	case Matroska:
		d, err := matroska.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.title, f.chapters, f.attached = d, d.Title, d.Chapters(), d
	case Ogg:
		d, err := ogg.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r = d
	case MPEGPS:
		d, err := mpegps.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.duration = d, d.Duration()
	case MPEGTS:
		d, err := mpegts.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.duration = d, d.Duration()
	case FLV:
		d, err := flv.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.title, f.duration = d, d.Title, d.Duration()
	case AVI:
		d, err := avi.NewReader(r)
		if err != nil {
			return nil, err
		}
		f.r, f.title, f.duration = d, d.Title, d.Duration()
	}
	return f, nil
}

// sniff returns the kind of file that begins with head, or "".
func sniff(head []byte) string {
	at := func(off int, s string) bool {
		return len(head) >= off+len(s) && string(head[off:off+len(s)]) == s
	}
	switch {
	case at(0, "RIFF") && at(8, "AVI "):
		return AVI
	case at(0, "\x1a\x45\xdf\xa3"):
		return Matroska
	case at(0, "OggS"):
		return Ogg
	case at(0, "FLV\x01"):
		return FLV
	case at(0, "\x00\x00\x01\xba"):
		return MPEGPS
	}
	for _, box := range []string{"ftyp", "styp", "moov", "mdat", "wide", "free", "skip", "pnot"} {
		if at(4, box) {
			return MP4
		}
	}
	if transport(head) {
		return MPEGTS
	}
	return ""
}

// transport reports whether head holds packets of a transport stream: a sync
// byte at the same place in several packets in a row. A recording may begin
// partway through a packet, and a Blu-ray one has 4 bytes before each.
func transport(head []byte) bool {
	const run = 5
	for _, size := range []int{188, 192, 204} {
		for off := 0; off < size && off < len(head); off++ {
			n := 0
			for n < run && off+n*size < len(head) && head[off+n*size] == 0x47 {
				n++
			}
			// A file of a few packets has no run of 5.
			short := len(head) < headSize && off+n*size >= len(head) && (n > 1 || off == 0 && len(head) == size)
			if n == run || n > 0 && short && off < 5 {
				return true
			}
		}
	}
	return false
}

// Format names the kind of file: MP4, Matroska, Ogg, MPEGTS, MPEGPS, AVI or FLV.
func (f *File) Format() string { return f.format }

// Reader returns the container's own reader, a *mp4.Reader,
// *matroska.Reader, *ogg.Reader, *mpegts.Reader, *mpegps.Reader,
// *avi.Reader or *flv.Reader. Reading or seeking through it moves the File
// too.
func (f *File) Reader() media.Demuxer { return f.r }

// Tracks returns the file's tracks. Do not change the slice. An Ogg file
// that is a chain of files lists more as it is read.
//
// Unlike mp4.Reader, it leaves Name empty where an MP4 file has only the
// words that programs put there, such as "VideoHandler".
func (f *File) Tracks() []media.Track {
	if f.tracks != nil {
		return f.tracks
	}
	return f.r.Tracks()
}

// generic reports whether an MP4 track's name says only which program or
// kind of handler made it.
func generic(name string) bool {
	return strings.HasSuffix(name, "Handler") || strings.HasPrefix(name, "Core Media ") ||
		strings.HasPrefix(name, "GPAC ") || strings.HasPrefix(name, "ISO Media file ")
}

// ReadPacket returns the next packet in file order, or io.EOF. A
// matroska.TrackError is passed through: the packets of the other tracks
// can still be read.
func (f *File) ReadPacket() (media.Packet, error) { return f.r.ReadPacket() }

// Seek moves to the last key packet at or before t on the track with that ID
// (0: the first video track, or else the first track), and that packet is the
// next one of the track. In an Ogg file it is the first packet that ends
// after t, so none at the very end. Seek needs the file to have been opened
// from an io.ReadSeeker.
func (f *File) Seek(track int, t time.Duration) error { return f.r.Seek(track, t) }

// Duration returns how long the file plays, or 0 if it does not say.
func (f *File) Duration() time.Duration {
	if f.duration > 0 {
		return f.duration
	}
	var d time.Duration
	for _, t := range f.r.Tracks() {
		if t.Timescale > 0 {
			d = max(d, media.ToDuration(t.Duration, t.Timescale))
		}
	}
	return d
}

// Title returns the file's title, or "".
func (f *File) Title() string { return f.title }

// Chapters returns the file's chapters in order, or nil. Those of MP4 and
// Matroska files are read.
func (f *File) Chapters() []media.Chapter { return f.chapters }

// Attachments returns the files inside the file, which Matroska files can
// have, such as the fonts of their subtitles. Like those of a
// matroska.Reader they need an io.ReadSeeker. Do not change the slice.
//
// Experimental: new in 1.5.
func (f *File) Attachments() []media.Attachment {
	if f.attached == nil {
		return nil
	}
	return f.attached.Attachments()
}

// ReadAttachment reads a file that Attachments lists, by its place there. The
// next packet stays the same.
//
// Experimental: new in 1.5.
func (f *File) ReadAttachment(i int) ([]byte, error) {
	if f.attached == nil {
		return nil, fmt.Errorf("demux: attachment %d: %w", i, fs.ErrNotExist)
	}
	return f.attached.ReadAttachment(i)
}
