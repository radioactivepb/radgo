package dash

import (
	"math"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/webget"
)

// meter measures the speed of the connection: the bytes of all requests
// together, over the time in which there was at least one.
type meter struct {
	mu     sync.Mutex
	active int
	since  time.Time
	busy   time.Duration // that hasn't been counted yet, and its bytes
	bytes  int64
	// Two averages, of which the lower one counts: one follows a
	// connection that gets slower at once, the other keeps one good moment
	// from being taken for a good connection.
	fast, slow average
}

// average is an exponentially weighted one.
type average struct{ sum, weight float64 }

func (a *average) add(v, weight, half float64) {
	keep := math.Pow(0.5, weight/half)
	a.sum, a.weight = a.sum*keep+v*(1-keep), a.weight*keep+(1-keep)
}

const (
	minSample = 16 << 10 // bytes: with fewer it is the delay that is measured
	fastHalf  = 2.0      // seconds, for the averages
	slowHalf  = 6.0
)

// trace is for webget.Request.
func (m *meter) trace(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.active > 0 {
		m.busy += now.Sub(m.since)
	}
	m.since = now
	switch n {
	case webget.Start:
		m.active++
	case webget.End:
		m.active--
		if m.bytes < minSample {
			return
		}
		took := max(m.busy.Seconds(), 0.001)
		speed := float64(m.bytes) * 8 / took
		// Each sample counts for something, or a fast connection, whose
		// requests take no time, would take long to be noticed.
		weight := max(took, 1)
		m.fast.add(speed, weight, fastHalf)
		m.slow.add(speed, weight, slowHalf)
		m.busy, m.bytes = 0, 0
	default:
		m.bytes += int64(n)
	}
}

// speed returns the bits per second, or 0 if nothing was measured yet.
func (m *meter) speed() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fast.weight == 0 {
		return 0
	}
	return int64(min(m.fast.sum/m.fast.weight, m.slow.sum/m.slow.weight, 1e15))
}

// family is a codec without its profile: what one decoder can go on with.
func family(codecs string) string {
	c, _, _ := strings.Cut(strings.TrimSpace(codecs), ",")
	c, rest, _ := strings.Cut(c, ".")
	switch c {
	case "avc1", "avc3":
		return media.CodecH264
	case "hvc1", "hev1":
		return media.CodecH265
	case "av01":
		return media.CodecAV1
	case "vp09", "vp9":
		return media.CodecVP9
	case "vp08", "vp8":
		return media.CodecVP8
	case "mp4a":
		if strings.EqualFold(rest, "6b") || rest == "69" {
			return media.CodecMP3
		}
		return media.CodecAAC
	}
	return strings.ToLower(c)
}

// offers returns the representations of a kind that can be played in p. Those
// for fast forward are left out.
func (r *Reader) offers(p *period, k media.Kind) (sets []*set, protected bool) {
	for _, s := range p.sets {
		if s.kind != k || s.trick {
			continue
		}
		c := *s
		c.reps = nil
		for _, v := range s.reps {
			if v.Protected {
				protected = true
				continue
			}
			if r.opt.Playable != nil && !r.opt.Playable(v.Representation) {
				continue
			}
			c.reps = append(c.reps, v)
		}
		if len(c.reps) > 0 {
			sets = append(sets, &c)
		}
	}
	return sets, protected
}

// within reports whether v is within the limits of the options.
func (o *Options) within(v *rep) bool {
	return (o.MaxBandwidth <= 0 || v.Bandwidth <= o.MaxBandwidth) && (o.MaxHeight <= 0 || v.Height <= o.MaxHeight)
}

// better reports whether v is the better picture.
func better(v, w *rep) bool {
	return v.Height > w.Height || v.Height == w.Height && v.Bandwidth > w.Bandwidth
}

// prefers reports whether v is nearer to what the limits ask for: the best
// within them, or the smallest.
func (o *Options) prefers(v, w *rep) bool {
	a, b := o.within(v), o.within(w)
	switch {
	case a != b:
		return a
	case a:
		return better(v, w)
	}
	return v.Bandwidth < w.Bandwidth
}

// pictures returns the representations that the picture can change between in
// a period: those of the set with the largest picture within the limits, and
// of sets of the same size the one that needs fewer bits for it. After the
// first period the codec has to stay.
func (r *Reader) pictures(p *period, codec string) ([]*rep, error) {
	sets, protected := r.offers(p, media.KindVideo)
	var best *set
	var top *rep // of best
	other := ""
	for _, s := range sets {
		var t *rep
		for _, v := range s.reps {
			if codec != "" && family(v.Codecs) != codec {
				other = v.Codecs
				continue
			}
			if t == nil || r.opt.prefers(v, t) {
				t = v
			}
		}
		if t == nil {
			continue
		}
		more := best == nil
		if !more {
			a, b := r.opt.within(t), r.opt.within(top)
			switch {
			case a != b || !a:
				more = r.opt.prefers(t, top)
			case s.primary != best.primary:
				more = s.primary
			case t.Height != top.Height:
				more = t.Height > top.Height
			default:
				more = family(t.Codecs) != family(top.Codecs) && t.Bandwidth < top.Bandwidth
			}
		}
		if more {
			best, top = s, t
		}
	}
	if best == nil {
		switch {
		case other != "":
			return nil, errUnsupported("the picture goes on with another codec: " + other)
		case protected:
			return nil, ErrProtected
		}
		return nil, nil
	}
	codec = family(top.Codecs)
	var out []*rep
	for _, s := range sets {
		if s != best && !contains(best.also, s.id) {
			continue
		}
		for _, v := range s.reps {
			if family(v.Codecs) == codec && r.opt.within(v) {
				out = append(out, v)
			}
		}
	}
	if len(out) == 0 {
		// None is within the limits: the smallest.
		small := best.reps[0]
		for _, v := range best.reps {
			if family(v.Codecs) == codec && (v.Bandwidth < small.Bandwidth || family(small.Codecs) != codec) {
				small = v
			}
		}
		out = []*rep{small}
	}
	return out, nil
}

func contains(ids []string, id string) bool {
	for _, s := range ids {
		if s == id && id != "" {
			return true
		}
	}
	return false
}

// sound returns the sound to take in a period, or nil. What it was before is
// taken again where there is such, as its decoder can't change.
func (r *Reader) sound(p *period, before *rep, budget int64) (*rep, error) {
	sets, protected := r.offers(p, media.KindAudio)
	var best *set
	rank := -1
	for _, s := range sets {
		n := 0
		for i, v := range [...]bool{
			roleOf(s, "alternate", "commentary", "description", "emergency", "karaoke") == "",
			s.primary,
			roleOf(s, "main") != "",
			primary(s.reps[0].Language) == primary(r.opt.Language) && r.opt.Language != "",
			strings.EqualFold(s.reps[0].Language, r.opt.Language) && r.opt.Language != "",
			before != nil && s.reps[0].Language == before.Language,
			before != nil && family(s.reps[0].Codecs) == family(before.Codecs) && s.reps[0].Channels == before.Channels,
		} {
			if v {
				n |= 1 << i
			}
		}
		if n > rank {
			best, rank = s, n
		}
	}
	if best == nil {
		if protected {
			return nil, ErrProtected
		}
		return nil, nil
	}
	var v *rep
	for _, w := range best.reps {
		switch {
		case v == nil:
			v = w
		case before != nil && (w.Codecs == before.Codecs) != (v.Codecs == before.Codecs):
			if w.Codecs == before.Codecs {
				v = w
			}
		case before != nil:
			if distance(w.Bandwidth, before.Bandwidth) < distance(v.Bandwidth, before.Bandwidth) {
				v = w
			}
		case w.Bandwidth <= budget && (w.Bandwidth > v.Bandwidth || v.Bandwidth > budget), v.Bandwidth > budget && w.Bandwidth < v.Bandwidth:
			v = w
		}
	}
	return v, nil
}

func distance(a, b int64) int64 { return max(a-b, b-a) }

func roleOf(s *set, names ...string) string {
	for _, r := range s.reps[0].Roles {
		if contains(names, r) {
			return r
		}
	}
	return ""
}

// primary is the language of a tag without region and script, where the codes
// of three letters that are common have become those of two.
func primary(tag string) string {
	s, _, _ := strings.Cut(strings.ToLower(tag), "-")
	if t := map[string]string{
		"eng": "en", "ger": "de", "deu": "de", "fre": "fr", "fra": "fr", "spa": "es", "ita": "it", "por": "pt", "dut": "nl", "nld": "nl",
		"rus": "ru", "jpn": "ja", "chi": "zh", "zho": "zh", "kor": "ko", "pol": "pl", "swe": "sv", "dan": "da", "nor": "no", "fin": "fi",
		"tur": "tr", "ara": "ar", "hin": "hi", "cze": "cs", "ces": "cs", "gre": "el", "ell": "el", "hun": "hu", "ukr": "uk",
	}[s]; t != "" {
		return t
	}
	return s
}

// pick returns the representation for the next segment at a speed, of which
// the sound needs some. now is the one before, or nil.
func (o *Options) pick(all []*rep, now *rep, speed, sound int64) *rep {
	var best, small *rep
	room := float64(speed - sound)
	for _, v := range all {
		if small == nil || v.Bandwidth < small.Bandwidth {
			small = v
		}
		if (o.Fixed || float64(v.Bandwidth) <= 0.75*room) && (best == nil || better(v, best)) {
			best = v
		}
	}
	if best == nil {
		best = small
	}
	if o.Fixed || now == nil {
		return best
	}
	// To stay takes less than to go up, so that it doesn't go to and fro.
	for _, v := range all {
		if v.ID == now.ID && better(v, best) && float64(v.Bandwidth) <= 0.95*room {
			return v
		}
	}
	return best
}

// lower returns the one to fetch instead of a segment of now that is late, or
// nil: left is what the rest of it will take at the speed it has now.
func (o *Options) lower(all []*rep, now *rep, speed float64, dur, left time.Duration) *rep {
	if o.Fixed {
		return nil
	}
	var best, small *rep
	for _, v := range all {
		if v.Bandwidth >= now.Bandwidth {
			continue
		}
		if small == nil || v.Bandwidth < small.Bandwidth {
			small = v
		}
		if float64(v.Bandwidth) <= 0.75*speed && (best == nil || v.Bandwidth > best.Bandwidth) {
			best = v
		}
	}
	if best == nil {
		best = small
	}
	if best == nil || float64(best.Bandwidth)*dur.Seconds()/max(speed, 1) > left.Seconds()/2 {
		return nil
	}
	return best
}
