package dash

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

const (
	maxManifest = 16 << 20
	maxReps     = 10000
	maxRuns     = 1 << 20
	maxPeriods  = 10000
	// Bytes: of one address, of all that are kept of a manifest, and of an
	// attribute such as an ID, which is there for each representation too.
	maxAddress   = 8 << 10
	maxAddresses = 64 << 20
	maxAttribute = 1 << 10
	maxTime      = 80 * 365 * 24 * time.Hour // of a duration, so that the sum of two fits; the time since 1970 has to
	never        = time.Duration(-1)         // a duration that isn't known
)

// The manifest as the file has it: ISO/IEC 23009-1, section 5.3.

type xmlMPD struct {
	XMLName    xml.Name `xml:"MPD"`
	Type       string   `xml:"type,attr"`
	Start      string   `xml:"availabilityStartTime,attr"`
	Duration   string   `xml:"mediaPresentationDuration,attr"`
	Update     string   `xml:"minimumUpdatePeriod,attr"`
	MinBuffer  string   `xml:"minBufferTime,attr"`
	Depth      string   `xml:"timeShiftBufferDepth,attr"`
	Delay      string   `xml:"suggestedPresentationDelay,attr"`
	BaseURL    []xmlBase
	Location   []string
	UTCTiming  []xmlDescriptor
	Period     []xmlPeriod
	Protection []xmlDescriptor `xml:"ContentProtection"`
}

type xmlBase struct {
	URL string `xml:",chardata"`
	// The same name stands for the same servers. DVB gives the order in
	// which to try: the lowest first.
	Name     string `xml:"serviceLocation,attr"`
	Priority string `xml:"priority,attr"`
	Offset   string `xml:"availabilityTimeOffset,attr"`
}

type xmlDescriptor struct {
	Scheme string `xml:"schemeIdUri,attr"`
	Value  string `xml:"value,attr"`
}

type xmlPeriod struct {
	Href     string `xml:"href,attr"` // xlink
	Start    string `xml:"start,attr"`
	Duration string `xml:"duration,attr"`
	BaseURL  []xmlBase
	xmlSegments
	Sets []xmlSet `xml:"AdaptationSet"`
}

// xmlSegments says where the segments are. What a level leaves out it has
// from the one above.
type xmlSegments struct {
	Base     *xmlAddress `xml:"SegmentBase"`
	List     *xmlAddress `xml:"SegmentList"`
	Template *xmlAddress `xml:"SegmentTemplate"`
}

type xmlAddress struct {
	Timescale  string           `xml:"timescale,attr"`
	Offset     string           `xml:"presentationTimeOffset,attr"`
	Duration   string           `xml:"duration,attr"`
	Number     string           `xml:"startNumber,attr"`
	EndNumber  string           `xml:"endNumber,attr"`
	IndexRange string           `xml:"indexRange,attr"`
	Early      string           `xml:"availabilityTimeOffset,attr"`
	Complete   string           `xml:"availabilityTimeComplete,attr"`
	Media      string           `xml:"media,attr"`
	InitName   string           `xml:"initialization,attr"`
	Init       *xmlPart         `xml:"Initialization"`
	Timeline   *xmlTimeline     `xml:"SegmentTimeline"`
	URLs       []xmlSegmentPart `xml:"SegmentURL"`
}

type xmlPart struct {
	URL   string `xml:"sourceURL,attr"`
	Range string `xml:"range,attr"`
}

type xmlSegmentPart struct {
	URL   string `xml:"media,attr"`
	Range string `xml:"mediaRange,attr"`
}

type xmlTimeline struct {
	S []struct {
		T *int64 `xml:"t,attr"`
		D int64  `xml:"d,attr"`
		R int64  `xml:"r,attr"`
	}
}

// xmlCommon has what both a set and a representation can say.
type xmlCommon struct {
	MimeType   string          `xml:"mimeType,attr"`
	Codecs     string          `xml:"codecs,attr"`
	Width      int             `xml:"width,attr"`
	Height     int             `xml:"height,attr"`
	FrameRate  string          `xml:"frameRate,attr"`
	SampleRate string          `xml:"audioSamplingRate,attr"`
	Channels   []xmlDescriptor `xml:"AudioChannelConfiguration"`
	Protection []xmlDescriptor `xml:"ContentProtection"`
	Essential  []xmlDescriptor `xml:"EssentialProperty"`
	Extra      []xmlDescriptor `xml:"SupplementalProperty"`
	BaseURL    []xmlBase
	xmlSegments
}

type xmlSet struct {
	ID          string `xml:"id,attr"`
	ContentType string `xml:"contentType,attr"`
	Language    string `xml:"lang,attr"`
	xmlCommon
	Role  []xmlDescriptor
	Label []string
	Reps  []xmlRep `xml:"Representation"`
}

type xmlRep struct {
	ID        string `xml:"id,attr"`
	Bandwidth int64  `xml:"bandwidth,attr"`
	xmlCommon
}

// manifest is what a Reader needs of one. It isn't changed once it is made.
type manifest struct {
	dynamic  bool
	start    time.Time     // the moment of time 0
	update   time.Duration // after which to ask again, or never
	depth    time.Duration // how far back segments are kept, or never
	delay    time.Duration // to stay behind what is newest, or never
	buffer   time.Duration
	periods  []*period
	timing   []xmlDescriptor
	location string
	date     time.Duration // how far the server's clock is ahead, by its answer
	whole    bool          // nothing will be added at the end
}

type period struct {
	xml        int           // its number in the file
	start, dur time.Duration // dur can be never, for the last one
	sets       []*set
}

func (p *period) end() time.Duration {
	if p.dur < 0 {
		return math.MaxInt64
	}
	return p.start + p.dur
}

type set struct {
	id      string
	kind    media.Kind
	also    []string // IDs of sets whose representations can take the place of this one's
	trick   bool     // for fast forward, or for players that know something we don't
	primary bool     // its role is that of the main one, or it has none
	reps    []*rep
}

type rep struct {
	Representation
	address
}

// Representation is one of the versions of a track that a manifest offers.
type Representation struct {
	ID            string
	Kind          media.Kind
	Bandwidth     int64  // bits per second
	Codecs        string // as RFC 6381 names them, such as "avc1.64001f"
	MimeType      string
	Width, Height int // 0 if not given
	FrameRate     float64
	SampleRate    int
	Channels      int
	Language      string
	Label         string   // a name to show
	Roles         []string // such as "main", "alternate", "commentary" or "subtitle"
	Protected     bool     // by DRM, so that it can't be played
}

// period returns the number of the period that t is in, or how many there are
// if it is after the last.
func (m *manifest) period(t time.Duration) int {
	i := sort.Search(len(m.periods), func(i int) bool { return m.periods[i].start > t })
	if i == len(m.periods) && t >= m.periods[i-1].end() {
		return i
	}
	return max(i-1, 0)
}

// parseManifest reads the manifest that was found at base.
func parseManifest(data []byte, base *url.URL) (*manifest, error) {
	var x xmlMPD
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("%w: not a manifest: %w", ErrFormat, err)
	}
	m := &manifest{dynamic: x.Type == "dynamic", timing: x.UTCTiming}
	var err error
	length := never
	for _, f := range []struct {
		to *time.Duration
		s  string
	}{{&length, x.Duration}, {&m.update, x.Update}, {&m.depth, x.Depth}, {&m.delay, x.Delay}, {&m.buffer, x.MinBuffer}} {
		if *f.to, err = parseDuration(f.s); err != nil {
			return nil, err
		}
	}
	if m.dynamic {
		if m.start, err = parseTime(x.Start); err != nil {
			return nil, err
		}
	}
	if len(x.Location) > 0 {
		if m.location, err = resolve(base, strings.TrimSpace(x.Location[0])); err != nil {
			return nil, err
		}
	}
	m.whole = !m.dynamic || length >= 0 || m.update < 0
	b := builder{protected: len(x.Protection) > 0}
	top, err := b.place(&place{bases: []origin{{url: base}}}, x.BaseURL)
	if err != nil {
		return nil, err
	}
	if err := m.addPeriods(&x, length); err != nil {
		return nil, err
	}
	for _, p := range m.periods {
		if err := b.period(p, &x.Period[p.xml], top); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// addPeriods finds out when each period is.
func (m *manifest) addPeriods(x *xmlMPD, length time.Duration) error {
	if len(x.Period) > maxPeriods {
		return fmt.Errorf("%w: periods", ErrTooLarge)
	}
	at := time.Duration(0) // where the next one begins if it doesn't say, or never
	for i := range x.Period {
		q := &x.Period[i]
		if q.Href == "urn:mpeg:dash:resolve-to-zero:2013" {
			continue
		}
		if q.Href != "" {
			return fmt.Errorf("%w: a period that is in another file", ErrUnsupported)
		}
		start, err := parseDuration(q.Start)
		if err != nil {
			return err
		}
		dur, err := parseDuration(q.Duration)
		if err != nil {
			return err
		}
		if start < 0 {
			if at < 0 || i == 0 && m.dynamic && len(x.Period) > 1 {
				continue // one that is announced, without a time yet
			}
			start = at
		}
		if n := len(m.periods); n > 0 {
			last := m.periods[n-1]
			if start < last.start {
				return fmt.Errorf("%w: periods out of order", ErrFormat)
			}
			last.dur = start - last.start // also if it says something else
		}
		m.periods = append(m.periods, &period{xml: i, start: start, dur: dur})
		if at = never; dur >= 0 {
			at = start + dur
		}
	}
	if len(m.periods) == 0 {
		return fmt.Errorf("%w: a manifest without periods", ErrFormat)
	}
	if last := m.periods[len(m.periods)-1]; length >= 0 && last.dur < 0 {
		last.dur = max(length-last.start, 0)
	}
	m.periods = slices.DeleteFunc(m.periods, func(p *period) bool { return p.dur == 0 && len(m.periods) > 1 })
	if len(m.periods) == 0 {
		return fmt.Errorf("%w: a manifest whose periods are empty", ErrFormat)
	}
	return nil
}

// place is where addresses begin: on one server, or on several that have the
// same files.
type place struct{ bases []origin }

// origin is a server, and how much earlier than they are complete segments can
// be had there.
type origin struct {
	url   *url.URL
	name  string // what files of one server have in common
	early time.Duration
}

// maxServers is how many servers are kept of those that a manifest names.
const maxServers = 8

// place goes on from p as BaseURL elements say. Several are all kept, in the order
// in which they are to be tried.
func (b *builder) place(p *place, x []xmlBase) (*place, error) {
	if len(x) == 0 {
		return p, nil
	}
	if len(x) > 1 {
		x = slices.Clone(x)
		rank := func(x xmlBase) int {
			n, err := strconv.Atoi(x.Priority)
			if err != nil {
				return 1
			}
			return n
		}
		slices.SortStableFunc(x, func(x, y xmlBase) int { return cmp.Compare(rank(x), rank(y)) })
	}
	out := &place{}
	var bad error
	for _, e := range x {
		ref := strings.TrimSpace(e.URL)
		if len(ref) > maxAddress || len(e.Name) > maxAttribute {
			return nil, fmt.Errorf("%w: an address", ErrTooLarge)
		}
		for _, o := range p.bases {
			if len(out.bases) >= maxServers {
				break
			}
			u, err := o.url.Parse(ref)
			if err != nil {
				bad = fmt.Errorf("%w: an address that cannot be read", ErrFormat)
				break
			}
			if slices.ContainsFunc(out.bases, func(q origin) bool { return *q.url == *u }) {
				continue
			}
			// One that isn't on the web counts only if there is no other:
			// then it is an error, unless what follows is absolute.
			if u.Scheme != "http" && u.Scheme != "https" && len(x) > 1 {
				continue
			}
			name := first(e.Name, o.name)
			if e.Name == "" && len(x) > 1 {
				name = u.String()
			}
			if err := b.keep(u.String()); err != nil {
				return nil, err
			}
			out.bases = append(out.bases, origin{u, name, o.early + early(e.Offset, "")})
		}
	}
	if len(out.bases) == 0 {
		if bad == nil {
			bad = fmt.Errorf("%w: no web address among those of the segments", ErrFormat)
		}
		return nil, bad
	}
	return out, nil
}

// early reads an availabilityTimeOffset. That of segments that come in parts
// while they are made is left out: here they are fetched once they are whole.
func early(s, complete string) time.Duration {
	f, err := strconv.ParseFloat(s, 64)
	switch {
	case err != nil || complete == "false" || !(f > 0):
		return 0
	case f > 1e6: // "INF"
		f = 1e6
	}
	return time.Duration(f * float64(time.Second))
}

// check reports whether the strings are short enough to be kept many times.
func (c *xmlCommon) check(more ...string) error {
	for _, s := range append(more, c.MimeType, c.Codecs, c.FrameRate, c.SampleRate) {
		if len(s) > maxAttribute {
			return fmt.Errorf("%w: an attribute", ErrTooLarge)
		}
	}
	return nil
}

// builder makes sets and representations, and counts them.
type builder struct {
	reps, runs int
	bytes      int // of addresses
	protected  bool
}

func (b *builder) period(p *period, x *xmlPeriod, at *place) error {
	at, err := b.place(at, x.BaseURL)
	if err != nil {
		return err
	}
	for i := range x.Sets {
		xs := &x.Sets[i]
		if len(xs.Reps) == 0 {
			continue
		}
		s := &set{id: xs.ID, primary: len(xs.Role) == 0}
		if err := xs.check(xs.ID, xs.ContentType, xs.Language, strings.Join(xs.Label[:min(len(xs.Label), 1)], "")); err != nil {
			return err
		}
		at, err := b.place(at, xs.BaseURL)
		if err != nil {
			return err
		}
		var roles []string
		for _, r := range xs.Role {
			if strings.HasPrefix(r.Scheme, "urn:mpeg:dash:role:") {
				if roles = append(roles, r.Value); len(roles) > 32 || len(r.Value) > maxAttribute {
					return fmt.Errorf("%w: roles", ErrTooLarge)
				}
			}
		}
		s.primary = s.primary || slices.Contains(roles, "main")
		for _, d := range xs.Extra {
			switch d.Scheme {
			case "urn:mpeg:dash:adaptation-set-switching:2016":
				for _, id := range strings.Split(d.Value, ",") {
					s.also = append(s.also, strings.TrimSpace(id))
				}
			case "http://dashif.org/guidelines/trickmode":
				s.trick = true
			}
		}
		s.trick = s.trick || unknown(xs.Essential)
		for j := range xs.Reps {
			xr := &xs.Reps[j]
			if b.reps++; b.reps > maxReps {
				return fmt.Errorf("%w: representations", ErrTooLarge)
			}
			if err := xr.check(xr.ID); err != nil {
				return err
			}
			if unknown(xr.Essential) {
				continue
			}
			r := &rep{Representation: Representation{
				ID: xr.ID, Bandwidth: max(xr.Bandwidth, 0), Codecs: first(xr.Codecs, xs.Codecs), MimeType: first(xr.MimeType, xs.MimeType),
				Width: max(xr.Width, xs.Width, 0), Height: max(xr.Height, xs.Height, 0), FrameRate: frameRate(first(xr.FrameRate, xs.FrameRate)),
				Language: xs.Language, Roles: roles,
				Protected: b.protected || len(xs.Protection) > 0 || len(xr.Protection) > 0,
			}}
			if len(xs.Label) > 0 {
				r.Label = strings.TrimSpace(xs.Label[0])
			}
			// A range of rates is for a set; the lower one is the core's.
			if f := strings.Fields(first(xr.SampleRate, xs.SampleRate)); len(f) > 0 {
				r.SampleRate, _ = strconv.Atoi(f[0])
			}
			if r.Channels = channels(xr.Channels); r.Channels == 0 {
				r.Channels = channels(xs.Channels)
			}
			r.Kind = kindOf(xs.ContentType, r.MimeType, r.Codecs)
			if s.kind == media.KindUnknown {
				s.kind = r.Kind
			}
			if r.Kind != s.kind || r.Kind == media.KindUnknown {
				continue
			}
			at, err := b.place(at, xr.BaseURL)
			if err != nil {
				return err
			}
			if r.address, err = b.address(at, p, r, x.xmlSegments, xs.xmlSegments, xr.xmlSegments); err != nil {
				return err
			}
			s.reps = append(s.reps, r)
		}
		if len(s.reps) > 0 {
			p.sets = append(p.sets, s)
		}
	}
	return nil
}

func first(s ...string) string {
	for _, s := range s {
		if s != "" {
			return s
		}
	}
	return ""
}

// unknown reports whether the properties have one that a player has to know
// to play the thing right and that isn't known here. Colours are in the
// stream as well.
func unknown(d []xmlDescriptor) bool {
	return slices.ContainsFunc(d, func(d xmlDescriptor) bool { return !strings.HasPrefix(d.Scheme, "urn:mpeg:mpegB:cicp:") })
}

func kindOf(content, mime, codecs string) media.Kind {
	major, _, _ := strings.Cut(mime, "/")
	c, _, _ := strings.Cut(codecs, ".")
	switch {
	case mime == "video/mp2t" || major == "image" || content == "image":
		return media.KindUnknown
	case content == "text", major == "text", mime == "application/ttml+xml", c == "wvtt", c == "stpp":
		return media.KindSubtitle
	case content == "video", major == "video":
		return media.KindVideo
	case content == "audio", major == "audio":
		return media.KindAudio
	}
	return media.KindUnknown
}

func channels(d []xmlDescriptor) int {
	for _, c := range d {
		n, err := strconv.Atoi(c.Value)
		if err != nil || n <= 0 || n > 64 {
			continue // Dolby's schemes have a bit for each place
		}
		if strings.Contains(c.Scheme, "23003:3") {
			return n
		}
		if strings.HasSuffix(c.Scheme, ":cicp:ChannelConfiguration") {
			if n < 15 {
				return []int{0, 1, 2, 3, 4, 5, 6, 8, 2, 3, 4, 7, 8, 24, 8}[n]
			}
		}
	}
	return 0
}

func frameRate(s string) float64 {
	a, b, over := strings.Cut(s, "/")
	n, err := strconv.ParseFloat(a, 64)
	if over && err == nil {
		var d float64
		if d, err = strconv.ParseFloat(b, 64); err == nil {
			n /= d
		}
	}
	if err != nil || !(n > 0 && n < 1000) {
		return 0
	}
	return n
}

// resolve makes ref absolute. Only web addresses are followed: a manifest
// from a server must not name files of this machine.
func resolve(base *url.URL, ref string) (string, error) {
	u, err := base.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("%w: an address that cannot be read", ErrFormat)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: an address of scheme %q", ErrFormat, u.Scheme)
	}
	return u.String(), nil
}

// parseDuration reads an xs:duration, such as "PT1H2M3.5S"; never for "".
func parseDuration(s string) (time.Duration, error) {
	if s == "" {
		return never, nil
	}
	bad := fmt.Errorf("%w: duration %.40q", ErrFormat, s)
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), "P")
	if !ok || rest == "" {
		return 0, bad
	}
	units := "YMWD"
	days := map[byte]float64{'Y': 365, 'M': 30, 'W': 7, 'D': 1}
	var sum float64 // seconds
	for rest != "" {
		if units != "HMS" && rest[0] == 'T' {
			units, rest = "HMS", rest[1:]
			continue
		}
		i := strings.IndexFunc(rest, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
		if i <= 0 || !strings.Contains(units, rest[i:i+1]) {
			return 0, bad
		}
		f, err := strconv.ParseFloat(rest[:i], 64)
		if err != nil {
			return 0, bad
		}
		switch u := rest[i]; {
		case units != "HMS":
			f *= days[u] * 86400
		case u == 'H':
			f *= 3600
		case u == 'M':
			f *= 60
		}
		sum += f
		rest = rest[i+1:]
	}
	if !(sum <= maxTime.Seconds()) {
		return 0, bad
	}
	// Apart, so that the nanoseconds of a long one are right.
	whole, part := math.Modf(sum)
	return time.Duration(whole)*time.Second + time.Duration(math.Round(part*1e6))*time.Microsecond, nil
}

// parseTime reads an xs:dateTime. One without a zone is in UTC.
func parseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() >= 1900 && t.Year() < 2200 {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: time %.40q", ErrFormat, s)
}
