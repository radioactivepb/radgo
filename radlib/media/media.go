// Package media holds the types shared by the container packages
// (media/mp4, media/matroska, media/ogg) and the codecs: tracks, packets
// and the codec names that tie a track to its decoder.
//
// A demuxer returns Packets in file order; Packet.Track matches Track.ID.
// Timestamps are in the track's time base (Track.Timescale ticks per
// second), so seconds are PTS / Timescale.
//
// # Quick start
//
//	const timescale = 90000
//	pts := media.FromDuration(2*time.Second, timescale) // 180000 ticks
//	fmt.Println(media.ToDuration(pts, timescale))     // 2s
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package media

import (
	"errors"
	"fmt"
	"math/bits"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Kind is the type of a track.
type Kind uint8

// Track kinds.
const (
	KindUnknown Kind = iota
	KindAudio
	KindVideo
	KindSubtitle
	KindData
)

// String returns the Kind as readable text.
func (k Kind) String() string {
	switch k {
	case KindAudio:
		return "audio"
	case KindVideo:
		return "video"
	case KindSubtitle:
		return "subtitle"
	case KindData:
		return "data"
	}
	return "unknown"
}

// Codec names. Containers map their own identifiers (MP4 sample entry
// types, Matroska CodecIDs, Ogg header magic) to these.
const (
	CodecOpus   = "opus"
	CodecVorbis = "vorbis"
	CodecFLAC   = "flac"
	CodecAAC    = "aac"
	CodecALAC   = "alac" // Apple Lossless
	CodecMP3    = "mp3"
	CodecAC3    = "ac3"  // AC-3 (Dolby Digital)
	CodecEAC3   = "eac3" // E-AC-3 (Dolby Digital Plus)
	CodecDTS    = "dts"  // DTS, also DTS-HD; there is no decoder for it here
	CodecPCM    = "pcm"  // see Track.PCM
	CodecAV1    = "av1"
	CodecVP8    = "vp8"
	CodecVP9    = "vp9"
	CodecH264   = "h264"
	CodecH265   = "h265"
	CodecTheora = "theora"
	CodecWebVTT = "webvtt"
	CodecText   = "text" // plain UTF-8 subtitles (S_TEXT/UTF8, tx3g)
	CodecASS    = "ass"  // ASS and SSA subtitles
	// CodecTTML is TTML subtitles in MP4: each packet is a document.
	//
	// Experimental: new in 1.5.
	CodecTTML = "stpp"
	// CodecPGS and CodecVobSub are subtitles of pictures, those of Blu-ray
	// discs and of DVDs; media/subtitle's PictureDecoder reads them.
	CodecPGS    = "pgs"
	CodecVobSub = "vobsub"
	// CodecDVBSub is the picture subtitles of DVB television, which
	// media/subtitle's PictureDecoder reads too. A packet is the segments
	// of one display set; CodecPrivate is the composition page and the
	// ancillary page (2 bytes each, big-endian) and the subtitling type.
	//
	// Experimental: new in 1.4.
	CodecDVBSub = "dvb_subtitle"
	// CodecTeletext is the teletext of European television, whose subtitle
	// pages media/subtitle's TeletextDecoder reads. A packet is the data of
	// one PES packet; CodecPrivate is the page, as the teletext descriptor
	// has it: the type times 8 plus the magazine, then the page number.
	//
	// Experimental: new in 1.5.
	CodecTeletext = "dvb_teletext"
	// CodecCEA608 and CodecCEA708 are closed captions in a track of their
	// own, as MP4 and QuickTime files have them; media/subtitle's
	// CaptionDecoder reads them, and the captions inside MPEG-2, H.264 and
	// H.265 video.
	//
	// Experimental: new in 1.5.
	CodecCEA608 = "eia_608"
	CodecCEA708 = "eia_708"
	// CodecMPEG1 and CodecMPEG2 are MPEG-1 and MPEG-2 video. A packet is a
	// picture with its start codes and the headers that come before it;
	// Key marks an I picture. CodecPrivate is the sequence header where the
	// container keeps one apart, otherwise nil.
	CodecMPEG1 = "mpeg1"
	CodecMPEG2 = "mpeg2"
	// CodecMPEG4 is MPEG-4 Part 2 video, which DivX and Xvid write. A packet
	// is a picture with its start codes and the headers that come before it,
	// or several. CodecPrivate is the headers where the container keeps them
	// apart, otherwise nil.
	//
	// Experimental: new in 1.4.
	CodecMPEG4 = "mpeg4"
	// CodecMJPEG is Motion JPEG. A packet is a JPEG image, or the two of an
	// interlaced frame's fields; those of QuickTime's format B have no
	// markers. CodecPrivate is the two bytes of QuickTime's fiel box where the
	// container has them: the fields of a frame, and their order.
	//
	// Experimental: new in 1.5.
	CodecMJPEG = "mjpeg"
	// CodecSpeex is Speex, as media/ogg and media/flv give it; media/speex
	// decodes it. CodecPrivate is the 80 bytes of Speex's header where the
	// container has them.
	//
	// Experimental: new in 1.6.
	CodecSpeex = "speex"
	// CodecWavPack is WavPack, as media/matroska gives it; media/wavpack
	// decodes it. CodecPrivate is the two bytes of the stream's version.
	//
	// Experimental: new in 1.6.
	CodecWavPack = "wavpack"
)

// PCMFormat describes uncompressed samples.
type PCMFormat struct {
	BitsPerSample int
	Float         bool
	BigEndian     bool
	// Signed says that 8-bit integer samples are signed, as in CAF and in
	// QuickTime's "twos" and "sowt". Without it they are unsigned, as in
	// Matroska and WAVE. Wider integers are always signed.
	//
	// Experimental: new in 1.3.
	Signed bool
}

// Track describes one elementary stream.
type Track struct {
	ID    int // container track number; Packet.Track refers to it
	Kind  Kind
	Codec string // one of the Codec constants, or the container's own ID when unknown

	// CodecPrivate is the codec's out-of-band setup data in the form its
	// decoder expects: the OpusHead packet for Opus, the
	// AudioSpecificConfig for AAC, the 24-byte ALACSpecificConfig for
	// Apple Lossless, the AVCDecoderConfigurationRecord for
	// H.264, the av1C box payload for AV1, the vpcC payload for VP9 in MP4,
	// the three Xiph-laced headers for Vorbis and Theora, the STREAMINFO
	// based fLaC header for FLAC.
	CodecPrivate []byte

	Timescale int64 // ticks per second of the track's timestamps
	Duration  int64 // presentation length in Timescale ticks (after CodecDelay); 0 if unknown
	// Language is an ISO 639-2 code, such as "eng", or a BCP 47 tag, such
	// as "pt-BR", as the file has it; "" if it says nothing.
	Language string
	Name     string // the track's title
	Default  bool   // one to play when the user chose no other
	// Forced marks subtitles that are to be shown even when the user has
	// subtitles off: those for signs and for speech in other languages.
	//
	// Experimental: new in 1.3.
	Forced bool

	// Audio.
	SampleRate int
	Channels   int
	PCM        PCMFormat
	// CodecDelay is the number of decoder output samples (at SampleRate,
	// for Opus always at 48 kHz) to drop at the start (Opus pre-skip, MP4
	// edit list, Matroska CodecDelay). SeekPreroll is how far before a seek
	// target decoding must start, in nanoseconds.
	CodecDelay  int64
	SeekPreroll int64
	// ExactEnd says that Duration is exact and that sound past it is padding
	// of the encoder, to be left out like the CodecDelay at the start.
	//
	// Experimental: new in 1.3.
	ExactEnd bool

	// Video.
	Width, Height               int
	DisplayWidth, DisplayHeight int     // 0 when equal to Width/Height
	FrameRate                   float64 // nominal, 0 if unknown
	Rotation                    int     // clockwise degrees from the MP4 matrix
	Color                       ColorInfo
}

// ColorInfo is the colour description stored by the container
// (MP4 colr nclx, Matroska Colour), using the ITU-T H.273 code points.
// Zero values mean unspecified. Readers report the code points a file
// stores, so a stored 2 (H.273 "unspecified") is also unspecified;
// decoders such as video/av1 report it as 0 so a frame's colour equals
// that of a track with no colour description.
type ColorInfo struct {
	Primaries, Transfer, Matrix int
	FullRange                   bool
	BitDepth                    int
}

// Packet is one coded frame (or a group of them, for codecs that pack
// several frames per packet such as Opus).
type Packet struct {
	Track    int
	PTS, DTS int64 // in the track's Timescale; DTS equals PTS when the container has no reordering
	Duration int64 // 0 if unknown
	Key      bool  // random access point
	Data     []byte
	// Discard is set on packets the container marks as decode-only
	// (for example Matroska's invisible frames).
	Discard bool
	// Pos is the packet's byte offset in the file, -1 when unknown.
	Pos int64
	// Padding is how much sound at the end of the packet is to be left out,
	// when the container says so (Matroska's DiscardPadding). Duration is
	// without it, but may be rounded. The audio decoders leave it out.
	//
	// Experimental: new in 1.3.
	Padding time.Duration
	// Additional is what the container keeps beside Data for the same
	// time: Matroska's BlockAdditional with the ID 1, which holds the
	// correction of hybrid WavPack sound and the transparency of VP8 and
	// VP9 video. It is nil when there is none.
	//
	// Experimental: new in 1.5.
	Additional []byte
}

// Chapter is a titled part of a recording.
//
// Experimental: new in 1.3.
type Chapter struct {
	Start, End time.Duration // from the start of the recording
	Title      string
	Language   string // of the title, as Track.Language
}

// Attachment is a file inside a video file, such as a font for its subtitles
// or a cover.
//
// Experimental: new in 1.5.
type Attachment struct {
	Name        string
	MediaType   string // such as "font/ttf"; files often have older names
	Description string
	Size        int64
}

// Demuxer is implemented by the container readers.
type Demuxer interface {
	// Tracks returns the file's tracks. Do not change the slice.
	Tracks() []Track
	// ReadPacket returns the next packet in file order, or io.EOF.
	ReadPacket() (Packet, error)
}

// FormatChange is the error with which the ReadPacket of some demuxers, such as
// media/dash's Reader, says that a track goes on in another format: with another
// codec, setup, size or sample rate. It is no fault. The next ReadPacket returns
// the packet that comes then, and Tracks has the new format; the track's ID and
// its Timescale stay. A program that knows FormatChange opens a new decoder; for
// others the error matches ErrUnsupported.
//
// Experimental: new in 1.5.
type FormatChange struct {
	Track Track
}

// Error says what the track goes on with.
func (e *FormatChange) Error() string {
	return fmt.Sprintf("media: track %d goes on in another format, %s", e.Track.ID, e.Track.Codec)
}

// Unwrap returns ErrUnsupported.
func (e *FormatChange) Unwrap() error { return ErrUnsupported }

// ErrInterrupted is the error of a ReadPacket that was waiting for more of a
// stream when a program called its demuxer's Interrupt, as media/dash's Reader
// has. Nothing is lost: the next ReadPacket waits again.
//
// Experimental: new in 1.5.
var ErrInterrupted = errors.New("media: interrupted")

// Seeker is implemented by demuxers that can seek. Seek moves to the last
// key frame at or before t on the given track (or the first video track,
// or the first track, when track is 0) so the next ReadPacket starts there.
// t can be less than 0, since a file that was cut can have packets from
// before its start: they come first in the file, and a t before all packets
// means the first one.
type Seeker interface {
	// Seek moves to the last key frame at or before t on the track with
	// that ID; 0 is the first video track, or else the first track.
	Seek(track int, t time.Duration) error
}

// Muxer is implemented by the container writers.
type Muxer interface {
	// AddTrack registers a track before the first WritePacket and returns
	// the ID that packets must use.
	AddTrack(t Track) (int, error)
	// WritePacket adds p to the track that p.Track names.
	WritePacket(p Packet) error
	// Close finishes the file; it does not close the underlying writer.
	Close() error
}

// ErrUnsupported is returned for valid files that use a feature the
// package does not implement.
var ErrUnsupported = errs.Unsupported("media: unsupported feature")

// ErrTooLarge is matched (through errors.Is) by every container reader's
// limit error: matroska.ErrTooLarge, mp4.ErrTooLarge and ogg.ErrTooLarge
// wrap it, so one check covers any Demuxer. The containers'
// NewReaderOptions set the limits.
var ErrTooLarge = errors.New("media: too large")

// ToDuration converts ticks in the given time base to a time.Duration,
// without overflow for any timestamp that fits a Duration.
func ToDuration(ticks, timescale int64) time.Duration {
	if timescale <= 0 {
		return 0
	}
	s := ticks / timescale
	r := ticks % timescale
	whole := time.Duration(s) * time.Second
	if r < 0 {
		return whole - time.Duration(fraction(-r, int64(time.Second), timescale))
	}
	return whole + time.Duration(fraction(r, int64(time.Second), timescale))
}

// FromDuration converts a time.Duration to ticks in the given time base,
// rounding toward negative infinity.
func FromDuration(d time.Duration, timescale int64) int64 {
	if timescale <= 0 {
		return 0
	}
	s := int64(d / time.Second)
	r := int64(d % time.Second)
	if r < 0 {
		s--
		r += int64(time.Second)
	}
	return s*timescale + fraction(r, timescale, int64(time.Second))
}

// fraction computes a*b/d for 0 <= a < d and b >= 0. The quotient
// fits because it cannot exceed b, even when the product overflows.
func fraction(a, b, d int64) int64 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	q, _ := bits.Div64(hi, lo, uint64(d))
	return int64(q)
}
