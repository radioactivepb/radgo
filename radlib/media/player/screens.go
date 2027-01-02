package player

import (
	"bytes"
	"slices"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

const (
	// maxHeld bounds the packets that are kept of all tracks of pictures. A
	// Blu-ray's have about 15 kB for each second of a track.
	maxHeld = 32 << 20
	// maxCatchUp is how many packets are decoded at once to know what shows.
	// One picture has a dozen in a transport stream.
	maxCatchUp = 512
)

// screens has a track of subtitles that are pictures. They are large, so what
// is kept are its packets, those around the place of the last one; they are
// decoded when their time has come. A packet can need the ones before it.
type screens struct {
	dec     *subtitle.PictureDecoder
	scale   int64
	packets []held // by at, then as they lie in the file
	seen    map[place]struct{}
	// next is the packet that dec takes next, or -1 if it has to begin anew.
	next int
	out  []*subtitle.Screen // the one that shows, and later ones
}

// maxLater is how many Screens are kept that show later. A DVD's can wait for
// a moment after its packet, but the next one comes only then.
const maxLater = 8

type held struct {
	at time.Duration
	p  media.Packet
}

func (h held) size() int { return len(h.p.Data) + 128 }

func newScreens(t media.Track) (*screens, error) {
	dec, err := subtitle.NewPictureDecoder(t)
	if err != nil {
		return nil, err
	}
	return &screens{dec: dec, scale: t.Timescale, seen: map[place]struct{}{}, next: -1}, nil
}

// put keeps a packet and reports whether it is a new one. x.mu is held.
func (s *screens) put(x *texts, p media.Packet) bool {
	key := place{p.Pos, p.PTS}
	if _, ok := s.seen[key]; ok {
		return false
	}
	s.seen[key] = struct{}{}
	p.Data = bytes.Clone(p.Data) // it may be part of something large
	h := held{at: media.ToDuration(p.PTS, s.scale), p: p}
	i := s.after(h.at)
	if p.Pos >= 0 {
		// In a transport stream a picture is in several packets, and those
		// after the first may have the times at which they are decoded, which
		// are earlier. They belong behind it.
		for k := i; k < len(s.packets) && s.packets[k].at-h.at < time.Second; k++ {
			if s.packets[k].p.Pos < p.Pos {
				i, h.at = k+1, s.packets[k].at
			}
		}
		for i > 0 && h.at-s.packets[i-1].at < time.Second && s.packets[i-1].p.Pos > p.Pos {
			i--
			s.packets[i].at = h.at
		}
	}
	s.packets = slices.Insert(s.packets, i, h)
	if i < s.next {
		s.next = -1
	}
	x.held += h.size()
	for x.held > maxHeld {
		x.drop(h.at)
	}
	return true
}

// after returns the index of the first packet after a moment.
func (s *screens) after(t time.Duration) int {
	return sort.Search(len(s.packets), func(i int) bool { return s.packets[i].at > t })
}

// drop forgets the packet that is farthest from a moment. x.mu is held.
func (x *texts) drop(near time.Duration) {
	var from *screens
	last, far := false, time.Duration(-1)
	for _, t := range x.tracks {
		if s := t.screens; s != nil && len(s.packets) > 0 {
			if d := (near - s.packets[0].at).Abs(); d > far {
				from, last, far = s, false, d
			}
			if d := (near - s.packets[len(s.packets)-1].at).Abs(); d > far {
				from, last, far = s, true, d
			}
		}
	}
	if from == nil {
		x.held = 0
		return
	}
	i := 0
	if last {
		i = len(from.packets) - 1
	}
	h := from.packets[i]
	from.packets = slices.Delete(from.packets, i, i+1)
	delete(from.seen, place{h.p.Pos, h.p.PTS})
	x.held -= h.size()
	if !last {
		from.next = max(from.next-1, -1)
	}
	from.next = min(from.next, len(from.packets))
}

// at returns what shows at a moment, or nil, and when that changes next: 0 if
// that isn't known.
func (s *screens) at(now time.Duration) (show *subtitle.Screen, next time.Duration) {
	n := s.after(now)
	if s.next < 0 || s.next > n || n-s.next > maxCatchUp {
		s.dec.Reset()
		s.out = nil
		s.next = max(s.after(now-lookBack), n-maxCatchUp)
	}
	for ; s.next < n; s.next++ {
		// What was good in a damaged one counts.
		got, _ := s.dec.Decode(s.packets[s.next].p)
		for i := range got {
			s.out = append(s.out, &got[i])
		}
		// Many packets can come before the one that shows: their pictures
		// are let go at once.
		if k := s.showing(now); k > 0 {
			s.out = slices.Delete(s.out, 0, k)
		}
		if len(s.out) > maxLater {
			s.out = slices.Delete(s.out, maxLater, len(s.out))
		}
	}
	if n < len(s.packets) {
		next = s.packets[n].at
	}
	sooner := func(t time.Duration) {
		if t > now && (next == 0 || t < next) {
			next = t
		}
	}
	for _, c := range s.out {
		sooner(c.Start)
	}
	k := s.showing(now)
	if k < 0 {
		return nil, next
	}
	s.out = slices.Delete(s.out, 0, k)
	c := s.out[0]
	if len(c.Pictures) == 0 || c.End > 0 && c.End <= now {
		return nil, next
	}
	sooner(c.End)
	return c, next
}

// showing returns the index in out of the last Screen that has begun, or -1.
func (s *screens) showing(now time.Duration) int {
	for i := len(s.out) - 1; i >= 0; i-- {
		if s.out[i].Start <= now {
			return i
		}
	}
	return -1
}

// listed has pictures of the program, which can be read in any order.
type listed struct {
	list subtitle.PictureList
	last int              // the one that was read last, or -1
	s    *subtitle.Screen // it, or nil if it is damaged
}

// at is as that of screens.
func (l *listed) at(now time.Duration) (show *subtitle.Screen, next time.Duration) {
	count := l.list.Len()
	n := sort.Search(count, func(i int) bool { return l.list.Start(i) > now })
	if n < count {
		next = l.list.Start(n)
	}
	if n == 0 {
		return nil, next
	}
	if l.last != n-1 {
		l.last, l.s = n-1, nil
		if s, err := l.list.Screen(n - 1); err == nil {
			l.s = &s
		}
	}
	if l.s == nil || len(l.s.Pictures) == 0 {
		return nil, next
	}
	if end := l.s.End; end > 0 {
		if end <= now {
			return nil, next
		}
		if next == 0 || end < next {
			next = end
		}
	}
	return l.s, next
}

// screen returns what a track of pictures shows at a moment. ok is false if
// the track isn't one.
func (x *texts) screen(id int, now time.Duration) (show *subtitle.Screen, next time.Duration, ok bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	t := x.tracks[id]
	if t != nil && t.list != nil {
		show, next = t.list.at(now)
		return show, next, true
	}
	if t == nil || t.screens == nil {
		return nil, 0, false
	}
	show, next = t.screens.at(now)
	return show, next, true
}

// jump is told that the place has changed: a picture that nothing ends would
// stay for good, when the packets between aren't known.
func (x *texts) jump() {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, t := range x.tracks {
		if t.screens != nil {
			t.screens.next = -1
		}
	}
}

// Pictures returns what subtitles that are pictures, those of Blu-ray discs
// and DVDs, show now, or nil, and how long it stays, as Cues does for those
// that are text. It is the same Screen until another one shows. Do not change
// it.
//
// One that began before the place of a seek shows under the conditions that
// Cues has.
func (p *Player) Pictures() (s *subtitle.Screen, stays time.Duration) {
	p.mu.Lock()
	id, playing := p.subtitle, p.state == Playing && !p.waiting
	p.mu.Unlock()
	if id == Off {
		return nil, 0
	}
	now := p.Position()
	s, next, ok := p.texts.screen(id, now)
	if !ok || !playing {
		return s, 0
	}
	return s, p.stays(now, next)
}

// stays returns how long until next, by the wall clock.
func (p *Player) stays(now, next time.Duration) time.Duration {
	stays := time.Second // later ones may not have been read yet
	if next > 0 {
		stays = min(stays, time.Duration(float64(next-now)/p.Speed()))
	}
	return max(stays, time.Millisecond)
}
