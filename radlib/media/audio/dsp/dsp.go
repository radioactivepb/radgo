// Package dsp has the filters between an audio decoder and what takes its
// samples: a sample rate converter, a channel mapper, an equalizer, a gain
// with a limiter, a tempo changer and a mixer. It also tells what the sound
// is like, for level meters and visualizers.
//
// Each filter is an audio.Source that reads from another audio.Source, so
// they chain, and whatever takes a Source (playback, a file writer) can
// use the end of the chain:
//
//   - Resampler changes the sample rate.
//   - Remix changes the channels, such as 5.1 to stereo, by their
//     speakers.
//   - Equalizer raises and lowers parts of the spectrum.
//   - Gain changes the volume and keeps the result within full scale.
//   - Tempo plays faster or slower without a change of pitch.
//   - Mixer adds several sources into one.
//   - PCM16 gives a source as bytes of 16 bit samples, for what takes those.
//   - Tap changes nothing and keeps the latest samples to look at.
//
// What a Tap keeps, or any other slice of samples, can be measured: Levels
// gives peak and RMS of each channel, and a Spectrum the level at each
// frequency or in bands.
//
// # Quick start
//
// Bring any file to 48 kHz stereo, one and a half times as fast:
//
//	func convert(dec audio.Source) (audio.Source, error) {
//		stereo, err := dsp.NewRemix(dec, audio.Stereo, nil)
//		if err != nil {
//			return nil, err
//		}
//		fast, err := dsp.NewTempo(stereo, &dsp.TempoOptions{Speed: 1.5})
//		if err != nil {
//			return nil, err
//		}
//		out, err := dsp.NewResampler(fast, 48000, nil)
//		if err != nil {
//			return nil, err
//		}
//		return dsp.NewGain(out, nil) // 0 dB: only the limiter
//	}
//
// Put a Remix that reduces the channels first, since everything after it
// then has less to do, and a Gain last but for a Tap: an Equalizer with
// raised bands, a Tempo (up to 1.42 times), a Resampler (slightly) and a
// Mixer (by the number of its inputs) can go above full scale even when
// their sources do not, and the Gain brings that back.
//
// Make the filters with their constructors; their zero values are not
// usable.
//
// # Showing what is heard
//
// A player reads ahead of what comes out of the speakers, so a meter must
// not show the samples read last. Put a Tap at the end of the chain and ask
// it for those around the position that is heard:
//
//	spec, err := dsp.NewSpectrum(tap.Format(), nil)
//	// ...
//	window := make([]float32, spec.Size()*tap.Format().Channels)
//	bars := make([]float32, 32)
//	// At every frame of the display:
//	tap.Window(window, player.Position()+int64(spec.Size()/2))
//	spec.Bands(bars, window) // in dB; 0 is a tone at full scale
//
// The window is centred on the position, since a Spectrum weighs the middle
// of its window the most. The half behind it is there because the player
// reads ahead by its latency, 100 ms by default.
//
// # Reading, errors and seeking
//
// The filters follow the rules of audio.Source. In particular:
//
//   - They pull. A read asks the source for what it needs and starts no
//     goroutine.
//   - An error that matches audio.ErrDamaged is passed on once, between
//     the samples from before and after the damage, and the next read
//     goes on. Only when more than 32 of them fall into the few
//     milliseconds that a filter looks ahead are the oldest passed on
//     early.
//   - At any other error of the source the filter first gives everything
//     from before it, and then returns that error on every call.
//   - A source that returns 0 samples without an error 100 times in a row
//     counts as failed with io.ErrNoProgress.
//
// Filters keep samples between calls. After the source was moved, such as
// with audio.Decoder.SeekFrame, or to go on after an error, call Reset;
// otherwise old samples come out before the new ones. One call to the
// last filter of a chain is enough: every Reset here first calls Reset of
// its source, if that has such a method without parameters, so it goes
// back through the chain, also through filters of your own. Only a Mixer
// does not pass it on to its inputs, since it cannot know which of them
// were moved.
//
// To seek while the end of a chain plays, use sound.Player.Do of
// sys/sound, which keeps the player from reading meanwhile and drops what
// it has queued: in the function given to Do call SeekFrame of the
// decoder, then Reset of the last filter. SeekFrame of the player itself
// works only for a decoder without filters behind it.
//
// Reads and Reset belong to one goroutine at a time, as with every Source.
// The methods whose doc says so, among them everything that changes a gain,
// the speed or the bands, may be called from any goroutine while another one
// reads. Such a change is ramped or blended in, so it does not click.
//
// The constructors panic when the source is nil.
//
// The Format of a filter has the BitsPerSample and Float of its source,
// although its samples are computed: they say which precision is worth
// keeping when the result is written to a file.
//
// # Broken samples
//
// Floating-point files can hold anything. Every filter replaces NaN by 0
// and limits samples to 2^32 times full scale (193 dB above it) as they
// come in, infinities included. So all output is finite, and what is not
// a sound disturbs the output only for as long as the filter's memory:
// some milliseconds, and up to 1.7 seconds until the limiter has let go
// completely.
//
// # Limits
//
// The memory of a filter depends on its format, not on the length of the
// stream. A format that would need more than 64 MiB is refused with
// ErrTooLarge. Ordinary formats need well under 1 MiB, except that a
// resampler between unrelated rates has a table of up to 3 MiB.
//
// # Status
//
// Experimental: the filters may still change; the interfaces of
// media/audio they work on are stable. The resampler, the channel factors
// and the equalizer are checked against ffmpeg, the rest by measurement. Not there yet: joining sources without
// a gap, looping, a source over samples in memory, pausing an input of a
// Mixer, pan, dither for files of 16 bits, a limiter for the wave between
// the samples (true peak), and a filter that changes the pitch.
package dsp

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Errors returned, possibly wrapped, by the constructors and by Mixer.Add.
var (
	// ErrFormat means that a filter cannot work with the format of its
	// source or cannot make the format asked for: a sample rate outside 1
	// to MaxSampleRate, no channels, a layout that does not fit the
	// channels, or an input whose format is not that of the mixer.
	ErrFormat = errors.New("dsp: format not usable")
	// ErrTooLarge means that a filter would need more than 64 MiB of
	// memory for this format. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("dsp: format needs too much memory", media.ErrTooLarge)
)

// MaxSampleRate is the highest sample rate, in frames per second, that the
// filters take and make.
const MaxSampleRate = 1 << 22

const (
	maxFloats = 64 << 20 / 4 // samples a filter may keep
	maxMarks  = 32           // damages remembered at once
	maxEmpty  = 100          // reads in a row that may give nothing
	block     = 1024         // frames asked from a source at once
	maxSample = 1 << 32      // samples are limited to this times full scale
)

var errCount = errors.New("dsp: source returned an impossible number of samples")

// checkFormat says whether the filters can work with f.
func checkFormat(f audio.Format) error {
	switch {
	case f.SampleRate < 1 || f.SampleRate > MaxSampleRate:
		return fmt.Errorf("%w: sample rate %d", ErrFormat, f.SampleRate)
	case f.Channels < 1:
		return fmt.Errorf("%w: %d channels", ErrFormat, f.Channels)
	case f.Layout != 0 && f.Layout.Channels() != f.Channels:
		return fmt.Errorf("%w: layout %#x for %d channels", ErrFormat, uint32(f.Layout), f.Channels)
	}
	return nil
}

// checkSize says whether a filter may keep this many frames.
func checkSize(frames, channels int) error {
	if float64(frames)*float64(channels) > maxFloats {
		return ErrTooLarge
	}
	return nil
}

// frames returns how many frames last ms milliseconds, at least least.
func frames(ms float64, rate, least int) int {
	return max(int(ms*float64(rate)/1000+0.5), least)
}

// clean makes every sample finite.
func clean(s []float32) {
	for i, v := range s {
		if v >= -maxSample && v <= maxSample {
			continue
		}
		switch {
		case v > 0:
			s[i] = maxSample
		case v < 0:
			s[i] = -maxSample
		default:
			s[i] = 0
		}
	}
}

// mark is a damage in front of the frame at pos.
type mark struct {
	pos int64
	err error
}

// input reads a source for a filter and sorts out its errors.
type input struct {
	src   audio.Source
	ch    int
	pos   int64  // frames taken so far
	end   error  // why there are no more; stays
	marks []mark // damages not yet passed on, by position
	empty int    // reads in a row that gave nothing
}

func newInput(src audio.Source, ch int) input {
	return input{src: src, ch: ch, marks: make([]mark, 0, maxMarks)}
}

// reset is forget, and Reset for the source if it is a filter too.
func (in *input) reset() {
	if r, ok := in.src.(interface{ Reset() }); ok {
		r.Reset()
	}
	in.forget()
}

// forget drops all errors, so that reads go on.
func (in *input) forget() {
	in.pos, in.end, in.empty = 0, nil, 0
	clear(in.marks)
	in.marks = in.marks[:0]
}

// full says that no further damage can be remembered. The filter must
// then pass on the oldest before it reads again.
func (in *input) full() bool { return len(in.marks) == maxMarks }

// due returns the oldest damage if it lies at or before pos, and forgets
// it.
func (in *input) due(pos int64) error {
	if len(in.marks) == 0 || in.marks[0].pos > pos {
		return nil
	}
	err := in.marks[0].err
	n := copy(in.marks, in.marks[1:])
	in.marks[n] = mark{}
	in.marks = in.marks[:n]
	return err
}

// read asks the source once for up to len(dst) samples and returns how
// many whole frames came. When it is 0, there was a damage, now in marks,
// or the end, now in end, or nothing. It must not be called after the end
// or when full.
func (in *input) read(dst []float32) int {
	n, err := in.src.ReadFloat32(dst)
	if n < 0 || n > len(dst) || n%in.ch != 0 {
		in.end = errCount
		return 0
	}
	clean(dst[:n])
	n /= in.ch
	in.pos += int64(n)
	switch {
	case err == nil && n == 0:
		if in.empty++; in.empty == maxEmpty {
			in.end = io.ErrNoProgress
		}
		return 0
	case errors.Is(err, audio.ErrDamaged):
		in.marks = append(in.marks, mark{in.pos, err})
	case err != nil:
		in.end = err
	}
	in.empty = 0
	return n
}

// pass is ReadFloat32 for a filter that keeps nothing.
func (in *input) pass(dst []float32) (int, error) {
	if len(dst) < in.ch {
		return 0, io.ErrShortBuffer
	}
	for {
		if err := in.due(in.pos); err != nil {
			return 0, err
		}
		if in.end != nil {
			return 0, in.end
		}
		if n := in.read(dst[:len(dst)/in.ch*in.ch]); n > 0 {
			return n * in.ch, nil
		}
	}
}
