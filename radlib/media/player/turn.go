package player

import (
	"bytes"
	"errors"
	"io"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// stream is a demuxer whose times are those of a broadcast or of several
// pieces put together, as media/dash's: it can begin in the middle, and the
// formats can change on the way. Packets lie where their times say.
type stream interface {
	media.Demuxer
	// Window returns from when to when Seek can go.
	Window() (from, to time.Duration)
	// Begin returns where it begins to play.
	Begin() time.Duration
}

// turn is the sound of such a stream. Frame n is that of the moment n/rate, for
// it goes by the packets' times at each place where it has to begin: at the
// start, after a seek and where the format changes, for which it opens another
// decoder. What that gives is made the format of the first one.
type turn struct {
	lane  *lane
	track media.Track // of the packets that come next
	// turned is called when a decoder begins.
	turned func()

	f     audio.Format // of the first decoder
	at    time.Duration
	pos   int64 // the next frame
	leg   *leg
	src   audio.Source // nil if a decoder has to be opened
	gap   int64        // frames of silence before those of src
	skip  int64        // frames of src that were there already
	began bool
}

// preroll is how much before the wanted moment a decoder begins, to get going.
const preroll = 250 * time.Millisecond

// newTurn opens the sound of l at a moment.
func newTurn(l *lane, at time.Duration) (*turn, error) {
	t := &turn{lane: l, track: l.track, at: at, turned: func() {}}
	return t, t.open()
}

// leg is the track up to where its format changes.
type leg struct {
	lane   *lane
	track  media.Track
	head   *media.Packet
	change *media.FormatChange
}

func (l *leg) Tracks() []media.Track { return []media.Track{l.track} }

func (l *leg) ReadPacket() (media.Packet, error) {
	if h := l.head; h != nil {
		l.head = nil
		return *h, nil
	}
	if l.change != nil {
		return media.Packet{}, io.EOF
	}
	p, err := l.lane.ReadPacket()
	if errors.As(err, &l.change) {
		return media.Packet{}, io.EOF
	}
	return p, err
}

// open opens a decoder for what comes next.
func (t *turn) open() error {
	from := t.at - preroll - time.Duration(t.track.SeekPreroll)
	for {
		p, err := t.lane.ReadPacket()
		var change *media.FormatChange
		var te *matroska.TrackError
		switch {
		case errors.As(err, &change):
			t.track = change.Track
			continue
		case errors.As(err, &te):
			continue
		case err != nil:
			return err
		}
		scale := max(t.track.Timescale, 1)
		if media.ToDuration(p.PTS+p.Duration, scale) < from {
			continue
		}
		l := &leg{lane: t.lane, track: t.track, head: &p}
		// What the track hides at its start can have been left out already, so
		// go by the times alone.
		first := media.ToDuration(p.PTS, scale)
		if t.track.Codec != media.CodecOpus {
			l.track.CodecDelay = 0
		} else { // its decoder always hides something
			first += media.ToDuration(t.track.CodecDelay, 48000)
		}
		dec, err := openSoundTrack(l, l.track)
		if l.change != nil && err != nil { // too short to make a sound
			t.track = l.change.Track
			continue
		}
		if err != nil {
			return err
		}
		if !t.began {
			t.began, t.f = true, dec.Format()
			t.pos = media.FromDuration(t.at, int64(t.f.SampleRate))
		}
		if t.src, err = convert(dec, t.f); err != nil {
			t.src = nil
			return err
		}
		off := media.FromDuration(first, int64(t.f.SampleRate)) - t.pos
		t.leg, t.gap, t.skip = l, max(off, 0), max(-off, 0)
		t.turned()
		return nil
	}
}

// convert makes src one of another format.
func convert(src audio.Source, f audio.Format) (audio.Source, error) {
	if g := src.Format(); g.Channels != f.Channels || g.Layout != f.Layout {
		to := f.Layout
		if to.Channels() != f.Channels {
			to = audio.DefaultLayout(f.Channels)
		}
		if g.Channels != f.Channels || g.Layout.Channels() == g.Channels {
			r, err := dsp.NewRemix(src, to, nil)
			if err != nil {
				return nil, err
			}
			src = r
		}
	}
	if src.Format().SampleRate != f.SampleRate {
		r, err := dsp.NewResampler(src, f.SampleRate, nil)
		if err != nil {
			return nil, err
		}
		src = r
	}
	return src, nil
}

func (t *turn) Format() audio.Format { return t.f }

func (t *turn) Length() int64 { return -1 }

func (t *turn) ReadFloat32(dst []float32) (int, error) {
	ch := t.f.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	for {
		if t.src == nil {
			if err := t.open(); err != nil {
				return 0, err
			}
		}
		if t.gap > 0 {
			n := min(int64(len(dst)/ch), t.gap)
			clear(dst[:int(n)*ch])
			t.gap -= n
			t.pos += n
			return int(n) * ch, nil
		}
		n, err := t.src.ReadFloat32(dst)
		if err == io.EOF && t.leg.change != nil {
			t.track, t.src = t.leg.change.Track, nil
			t.at = media.ToDuration(t.pos, int64(t.f.SampleRate))
			continue
		}
		if err != nil {
			return 0, err
		}
		if t.skip > 0 {
			k := min(int64(n/ch), t.skip)
			t.skip -= k
			if n = copy(dst, dst[int(k)*ch:n]); n == 0 {
				continue
			}
		}
		t.pos += int64(n / ch)
		return n, nil
	}
}

func (t *turn) SeekFrame(frame int64) error {
	at := media.ToDuration(frame, int64(t.f.SampleRate))
	if err := t.lane.Seek(t.track.ID, at); err != nil {
		return err
	}
	t.at, t.pos, t.src = at, frame, nil
	return nil
}

// sameFormat reports whether a decoder for a can go on with b.
func sameFormat(a, b *media.Track) bool {
	return a == b || a.Codec == b.Codec && a.SampleRate == b.SampleRate && a.Channels == b.Channels && a.PCM == b.PCM && bytes.Equal(a.CodecPrivate, b.CodecPrivate)
}
