package dash

import (
	"bytes"
	"context"
	"fmt"
	"hash/maphash"
	"io"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// Subtitles reads all of the subtitles of Representations()[i], which are
// WebVTT or TTML, as files or in MP4, with their times as the Reader's packets
// have them. A live stream gives what its manifest lists now. For others, such
// as TTML whose subtitles are pictures, the error matches ErrUnsupported. It may
// be called while another goroutine reads packets.
func (r *Reader) Subtitles(ctx context.Context, i int) (*subtitle.Script, error) {
	if i < 0 || i >= len(r.offered) || r.offered[i].Kind != media.KindSubtitle {
		return nil, errUnsupported("no such subtitles")
	}
	want := r.offered[i]
	switch {
	case want.Protected:
		return nil, ErrProtected
	case strings.Contains(want.Codecs, "im1i") && !strings.Contains(want.Codecs, "im1t"):
		return nil, errUnsupported("subtitles that are pictures")
	case !want.plain() && !strings.HasPrefix(want.Codecs, "wvtt") && !strings.HasPrefix(want.Codecs, "stpp"):
		return nil, errUnsupported("subtitles of the kind " + first(want.Codecs, want.MimeType))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.life, cancel)()
	t := &texts{r: r, out: &subtitle.Script{Format: want.format()}, seen: map[seenCue]bool{}, seed: maphash.MakeSeed(), left: subtitle.DefaultMaxBytes}
	for _, p := range r.current().periods {
		if v := p.subtitles(want); v != nil {
			if err := t.period(ctx, p, v); err != nil {
				return nil, err
			}
		}
	}
	return t.out, nil
}

// plain reports whether the segments are text files, not in a container.
func (v *Representation) plain() bool {
	return v.MimeType == "text/vtt" || v.MimeType == "application/ttml+xml"
}

func (v *Representation) format() subtitle.Format {
	if strings.HasPrefix(v.Codecs, "stpp") || v.MimeType == "application/ttml+xml" {
		return subtitle.TTML
	}
	return subtitle.WebVTT
}

// subtitles returns what goes on with want in p, or nil.
func (p *period) subtitles(want Representation) *rep {
	var like *rep
	for _, s := range p.sets {
		for _, v := range s.reps {
			if v.Kind != want.Kind || v.Language != want.Language || v.MimeType != want.MimeType || v.Protected {
				continue
			}
			if v.ID == want.ID {
				return v
			}
			if like == nil {
				like = v
			}
		}
	}
	return like
}

// maxTexts is how many segments subtitles can have: a day's, of two seconds.
const maxTexts = 50000

// maxKept is how many bytes the cues of all segments can have, as far as they
// can be counted. A document can have more than it is long itself, for a text
// that stays is in each cue of its time.
const maxKept = 64 << 20

// seenCue is a cue that was there, with a hash of its text.
type seenCue struct {
	start, end time.Duration
	text       uint64
}

// texts gathers cues.
type texts struct {
	r     *Reader
	out   *subtitle.Script
	seen  map[seenCue]bool
	seed  maphash.Seed
	size  int   // bytes of the cues so far
	left  int64 // bytes that may still be read
	asked int   // segments
}

func (t *texts) get(ctx context.Context, p part) ([]byte, error) {
	a, err := t.r.get(ctx, p, t.left, nil)
	t.left -= int64(len(a.Data))
	return a.Data, err
}

func (t *texts) period(ctx context.Context, p *period, v *rep) error {
	if v.plain() && v.file != nil {
		// Its times count from the period's start.
		data, err := t.get(ctx, *v.file)
		if err != nil {
			return err
		}
		return t.parse(data, p.start, p)
	}
	v, err := t.r.indexed(ctx, v, p)
	if err != nil {
		return err
	}
	shift := p.start - media.ToDuration(v.zero, v.scale)
	var start []byte
	if v.init != nil {
		f, err := t.r.file(ctx, *v.init)
		if err != nil {
			return err
		}
		start = f.data
	}
	at, exact := time.Duration(0), true
	newest := maxTime
	if m := t.r.current(); m.dynamic {
		oldest, now := t.r.window(m)
		at, newest = max(oldest-p.start, 0), now-p.start+v.early
	}
	for {
		seg, ok, err := v.find(at, exact)
		if err != nil {
			return err
		}
		if !ok || seg.end > newest || p.dur >= 0 && seg.start >= p.dur {
			return nil
		}
		if p.dur < 0 && !t.r.current().dynamic {
			if _, listed := v.known(); !listed {
				return fmt.Errorf("%w: subtitles without end", ErrFormat)
			}
		}
		if t.asked++; t.asked > maxTexts {
			return fmt.Errorf("%w: segments of subtitles", ErrTooLarge)
		}
		at, exact = seg.end, false
		data, err := t.get(ctx, seg.part)
		if err != nil {
			return err
		}
		if v.plain() {
			err = t.parse(data, shift, p)
		} else {
			err = t.packets(&chunk{init: start, data: data}, shift, p)
		}
		if err != nil {
			return err
		}
	}
}

func (t *texts) parse(data []byte, shift time.Duration, p *period) error {
	s, err := subtitle.Parse(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("dash: subtitles: %w", err)
	}
	return t.add(s.Cues, shift, p)
}

// packets reads the cues of an MP4 segment.
func (t *texts) packets(c *chunk, shift time.Duration, p *period) error {
	d, err := c.open(subtitle.DefaultMaxBytes)
	if err != nil {
		return err
	}
	for _, track := range d.Tracks() {
		if track.Kind != media.KindSubtitle {
			continue
		}
		dec, err := subtitle.NewDecoder(track)
		if err != nil {
			return fmt.Errorf("dash: subtitles: %w", err)
		}
		for {
			pkt, err := d.ReadPacket()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if pkt.Track != track.ID {
				continue
			}
			cues, err := dec.Decode(pkt)
			if err != nil {
				return fmt.Errorf("dash: subtitles: %w", err)
			}
			if err := t.add(cues, shift, p); err != nil {
				return err
			}
		}
	}
	return errUnsupported("subtitles in an unknown form")
}

// later returns t moved by d. A cue without an end has the largest time.
func later(t, d time.Duration) time.Duration {
	if d > 0 && t > endless-d {
		return endless
	}
	return t + d
}

// add keeps the cues that are within the period.
func (t *texts) add(cues []subtitle.Cue, shift time.Duration, p *period) error {
	for _, c := range cues {
		// Those that are left out count too: they have been work.
		t.size += 100 + len(c.Text)
		for _, r := range c.Runs {
			t.size += 100 + len(r.Text)
		}
		if t.size > maxKept {
			return fmt.Errorf("%w: the text of subtitles", ErrTooLarge)
		}
		c.Start, c.End = max(later(c.Start, shift), p.start), min(later(c.End, shift), p.end())
		if c.Start >= c.End {
			continue
		}
		c.Start, c.End = c.Start-t.r.base, c.End-t.r.base
		// A cue that spans two segments is in both: whole, or as two
		// pieces that follow on each other.
		if n := len(t.out.Cues); n > 0 {
			if l := &t.out.Cues[n-1]; l.Text == c.Text && l.End == c.Start && l.Align == c.Align && l.Layer == c.Layer {
				l.End = c.End
				continue
			}
		}
		key := seenCue{c.Start, c.End, maphash.String(t.seed, c.Text)}
		if t.seen[key] {
			continue
		}
		t.seen[key] = true
		if len(t.out.Cues) >= subtitle.DefaultMaxCues {
			return fmt.Errorf("%w: cues", ErrTooLarge)
		}
		t.out.Cues = append(t.out.Cues, c)
	}
	return nil
}
