package hls

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// maxTexts is how many segments subtitles can have: a day's, of two seconds.
// Each is a request of its own, also when there is nothing in it.
const maxTexts = 50000

// Subtitles reads all of the subtitles of Renditions()[i], which are WebVTT
// in segments, with their times as the Reader's packets have them. A live
// stream gives what its playlist lists now. It may be called while another
// goroutine reads packets only before the first ReadPacket or between calls.
func (r *Reader) Subtitles(ctx context.Context, i int) (*subtitle.Script, error) {
	if i < 0 || i >= len(r.renditions) || r.renditions[i].Type != "SUBTITLES" || r.renditions[i].URL == "" {
		return nil, fmt.Errorf("%w: no such subtitles", ErrUnsupported)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.life, cancel)()
	list, err := r.load(ctx, r.renditions[i].URL)
	if err != nil {
		return nil, err
	}
	if len(list.segments) > maxTexts {
		return nil, fmt.Errorf("%w: segments of subtitles", ErrTooLarge)
	}
	out := &subtitle.Script{Format: subtitle.WebVTT}
	seen := map[string]bool{}
	left := int64(subtitle.DefaultMaxBytes)
	shift := r.streams[0].shift
	for _, seg := range list.segments {
		if seg.key != nil {
			return nil, fmt.Errorf("%w: encrypted subtitles", ErrUnsupported)
		}
		data, _, err := r.c.get(ctx, seg.url, seg.off, seg.length, left)
		if err != nil {
			return nil, err
		}
		left -= int64(len(data))
		script, err := subtitle.Parse(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("hls: subtitles: %w", err)
		}
		add, ok := timestampMap(data)
		if ok {
			add += shift
		}
		for _, c := range script.Cues {
			// A map that puts cues far before the start belongs to
			// another clock: their own times are the better guess.
			if ok && c.Start+add > -10*time.Second {
				c.Start, c.End = c.Start+add, c.End+add
			}
			// A cue that spans two segments is in both.
			key := fmt.Sprint(c.Start, c.End, c.Text)
			if seen[key] {
				continue
			}
			seen[key] = true
			if len(out.Cues) >= subtitle.DefaultMaxCues {
				return nil, fmt.Errorf("%w: cues", ErrTooLarge)
			}
			out.Cues = append(out.Cues, c)
		}
	}
	return out, nil
}

// timestampMap reads "X-TIMESTAMP-MAP=MPEGTS:900000,LOCAL:00:00:00.000"
// (RFC 8216, section 3.5) and returns what takes a cue's time to the time of
// the transport stream's clock.
func timestampMap(data []byte) (time.Duration, bool) {
	head := string(data[:min(len(data), 4096)])
	_, rest, ok := strings.Cut(head, "X-TIMESTAMP-MAP=")
	if !ok {
		return 0, false
	}
	line, _, _ := strings.Cut(rest, "\n")
	var ticks int64
	var local time.Duration
	var have int
	for _, part := range strings.Split(strings.TrimSpace(line), ",") {
		name, value, _ := strings.Cut(part, ":")
		switch name {
		case "MPEGTS":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 || n >= 1<<33 {
				return 0, false
			}
			ticks, have = n, have|1
		case "LOCAL":
			d, ok := clockTime(value)
			if !ok {
				return 0, false
			}
			local, have = d, have|2
		}
	}
	return media.ToDuration(ticks, 90000) - local, have == 3
}

// clockTime reads hh:mm:ss.ttt or mm:ss.ttt.
func clockTime(s string) (time.Duration, bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var d time.Duration
	for _, p := range parts[:len(parts)-1] {
		n, err := strconv.ParseUint(p, 10, 20)
		if err != nil {
			return 0, false
		}
		d = d*60 + time.Duration(n)*time.Minute
	}
	sec, err := strconv.ParseFloat(parts[len(parts)-1], 64)
	if err != nil || !(sec >= 0 && sec < 61) {
		return 0, false
	}
	return d + time.Duration(sec*float64(time.Second)), true
}
