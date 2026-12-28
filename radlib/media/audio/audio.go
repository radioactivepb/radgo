// Package audio holds what the audio decoders (media/aac, media/ac3, media/aiff,
// media/alac, media/flac, media/mp3, media/opus, media/vorbis, media/wav) share: the
// description of a stream, the channel layout, and the small interfaces that
// decoders, filters and playback use to pass samples along. It has no codec
// code; open a file with the package of its format.
//
// # Samples and frames
//
// A sample is one value of one channel. A frame is one sample for every
// channel, all taken at the same moment. Slices of samples are always
// interleaved: for stereo left, right, left, right. Channels come in the
// order of the Layout bits, which is the order WAVE and FLAC files use.
// Slice lengths and the n that reads return count samples; stream
// lengths and positions count frames.
//
// ReadFloat32 gives samples with full scale from -1 to 1. That is exact
// for sources of up to 24 bits. A decoder of a lossless format also
// implements IntSource, whose ReadInt32 gives the integers as stored.
//
// # Quick start
//
// Everything that plays or converts audio can take a Source:
//
//	func peak(src audio.Source) (float32, error) {
//		var top float32
//		buf := make([]float32, 1024*src.Format().Channels)
//		for {
//			n, err := src.ReadFloat32(buf)
//			for _, v := range buf[:n] {
//				top = max(top, v, -v)
//			}
//			if err == io.EOF {
//				return top, nil
//			}
//			if err != nil && !errors.Is(err, audio.ErrDamaged) {
//				return top, err
//			}
//		}
//	}
//
// Frame counts turn into times with media.ToDuration(frames, rate) and
// back with media.FromDuration.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Source, IntSource and Decoder never get another
// method, since programs implement them; what is new comes as an interface
// of its own. The decoders, the filters in media/audio/dsp (which is
// Experimental) and playback in sys/sound use them, and a test checks that
// the decoders do the same at the end of a file, with damage, after an error
// of the input and when they seek.
package audio

import (
	"errors"
	"io"
	"math/bits"
)

// Errors that decoders wrap.
var (
	// ErrDamaged is matched (through errors.Is) by the error a decoder
	// returns when a part of the stream was damaged and is lost. The
	// decoder stays usable: the next read goes on after the damage, and
	// every such error moves it forward, so a player may skip them all.
	//
	// The decoders here replace what is lost, as far as they know how much
	// it is: by silence, or in media/opus by a continuation of the sound.
	// So what follows keeps its time. A file that was cut off ends with
	// io.EOF, and not every format can tell: compare the frames read with
	// Decoder.Length if it matters.
	ErrDamaged = errors.New("audio: damaged data")

	// ErrNotSeekable is matched by the error of SeekFrame when the input
	// cannot seek, such as a network stream. The decoder is not changed
	// by the call.
	ErrNotSeekable = errors.New("audio: input is not seekable")
)

// Format describes the samples of a stream.
type Format struct {
	// SampleRate is the number of frames per second, more than 0.
	SampleRate int
	// Channels is the number of samples in a frame, at least 1.
	Channels int
	// Layout says which speaker each channel is for. It is 0 when the
	// channels have no known positions; otherwise it has exactly
	// Channels bits set.
	Layout Layout
	// BitsPerSample is the size of the stored samples: 1 to 32 for
	// integers, 32 or 64 for floating point. It is the range of
	// IntSource.ReadInt32. Lossy codecs have no such size and leave it 0.
	BitsPerSample int
	// Float says that the stored samples are floating point.
	Float bool
}

// Source is a stream of samples: a decoder, or a filter that reads from
// another Source. Use a Source from one goroutine at a time.
//
// A Source has no Close. Whoever opened the input closes it, after the last
// read. A read waits as long as the input does; if that is a network stream,
// closing it ends the wait.
type Source interface {
	// Format describes the samples. It does not change during the life
	// of the Source.
	Format() Format

	// ReadFloat32 fills dst from its start with interleaved samples,
	// full scale -1 to 1, and returns how many it wrote, always whole
	// frames. It may write fewer than fit; ReadFull asks again. Samples
	// of a floating-point source are passed on as they are and may be
	// outside -1 to 1.
	//
	// An error always comes with n == 0, so there is nothing to
	// handle before it, and n is never 0 without an error. The end of the stream is io.EOF. After an error
	// that matches ErrDamaged the next call goes on behind the damage;
	// any other error is returned again by later calls. When dst has no
	// room for one frame the error is io.ErrShortBuffer and nothing is
	// lost.
	//
	// dst is not kept.
	ReadFloat32(dst []float32) (n int, err error)
}

// IntSource is implemented by sources that can give integer samples
// without a change, for exact copies and for 32-bit files, whose lowest
// bits a float32 cannot hold.
type IntSource interface {
	// ReadInt32 is Source.ReadFloat32 with the samples as signed
	// integers of Format.BitsPerSample bits: a 16-bit source gives
	// -32768 to 32767. The two methods can be mixed; both move the same
	// position. For a source with floating-point samples it returns an
	// error that matches errors.ErrUnsupported.
	ReadInt32(dst []int32) (n int, err error)
}

// Decoder is a Source that reads a file. Every decoder package here has
// a Reader type that implements it.
type Decoder interface {
	Source

	// Length returns the length of the stream in frames, or -1 when it
	// is not known. It repeats what the file says, so use it for display
	// and seek bars; to decode, read until io.EOF. The first call may
	// have to look through the file, so like a read it must not run while
	// another goroutine uses the Decoder.
	Length() int64

	// SeekFrame moves to a frame, counted from 0 at the start, so that
	// the next read begins exactly there. A frame at or past the end
	// makes the next read return io.EOF, and a later SeekFrame can go back.
	// If the input cannot seek, the error matches ErrNotSeekable;
	// SeekFrame(0) on a new decoder is a cheap way to find out. A frame
	// less than 0 is an error. Neither of these two changes anything.
	// After any other error the position is unknown and reads fail until a
	// SeekFrame succeeds.
	SeekFrame(frame int64) error
}

// ReadFull reads until dst is full. It returns fewer than len(dst)
// samples only with an error, which it got after them: unlike a direct
// read, n may then be more than 0. An error that matches ErrDamaged can
// be followed by another ReadFull for the rest. If len(dst) is not a
// multiple of the channel count, ReadFull stops at the last whole frame
// with io.ErrShortBuffer.
func ReadFull(src Source, dst []float32) (n int, err error) {
	for n < len(dst) {
		m, err := src.ReadFloat32(dst[n:])
		if err != nil {
			return n, err
		}
		if m <= 0 {
			return n, io.ErrNoProgress
		}
		n += m
	}
	return n, nil
}

// Layout is a set of speaker positions, one bit each, with the values of
// the channel mask in WAVE files. The channels of a frame are in the
// order of the bits, lowest first. Codecs that store another order
// (Vorbis, Opus) are reordered by their decoders.
type Layout uint32

// Speaker positions.
const (
	FrontLeft Layout = 1 << iota
	FrontRight
	FrontCenter
	LowFrequency
	BackLeft
	BackRight
	FrontLeftOfCenter
	FrontRightOfCenter
	BackCenter
	SideLeft
	SideRight
	TopCenter
	TopFrontLeft
	TopFrontCenter
	TopFrontRight
	TopBackLeft
	TopBackCenter
	TopBackRight
)

// Common layouts.
const (
	Mono       = FrontCenter
	Stereo     = FrontLeft | FrontRight
	Quad       = Stereo | BackLeft | BackRight
	Surround50 = Quad | FrontCenter
	Surround51 = Surround50 | LowFrequency
	Surround71 = Surround51 | SideLeft | SideRight
)

// Channels returns the number of speakers in l.
func (l Layout) Channels() int { return bits.OnesCount32(uint32(l)) }

// DefaultLayout returns the layout that a file with this many channels
// has when it does not name one, as the FLAC format defines it for 1 to
// 8 channels (RFC 9639 section 9.1.3). For other counts it returns 0,
// no known positions.
func DefaultLayout(channels int) Layout {
	switch channels {
	case 1:
		return Mono
	case 2:
		return Stereo
	case 3:
		return Stereo | FrontCenter
	case 4:
		return Quad
	case 5:
		return Surround50
	case 6:
		return Surround51
	case 7:
		return Stereo | FrontCenter | LowFrequency | BackCenter | SideLeft | SideRight
	case 8:
		return Surround71
	}
	return 0
}

// LayoutFromMask turns the channel mask of a file into the layout of a
// stream with this many channels. A mask with more speakers than
// channels loses its highest ones, as WAVE prescribes; one with fewer
// says nothing certain about the channels and gives 0.
func LayoutFromMask(mask uint32, channels int) Layout {
	l := Layout(mask)
	for l.Channels() > channels {
		l &^= 1 << (bits.Len32(uint32(l)) - 1)
	}
	if l.Channels() < channels {
		return 0
	}
	return l
}
