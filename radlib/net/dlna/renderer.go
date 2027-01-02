package dlna

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Renderer is a TV, speaker or program that plays what it is told to. Its
// methods may be called from several goroutines.
type Renderer struct {
	Device
	transport, rendering, manager service

	mu     sync.Mutex
	volume int // the largest that it takes; 0: not asked yet
}

// State is what a renderer is doing.
type State uint8

// The states. Loading is a renderer that is getting ready to play.
const (
	Unknown State = iota
	Empty         // nothing is loaded
	Stopped
	Loading
	Playing
	Paused
)

// Status is where a renderer is.
type Status struct {
	State    State
	Position time.Duration
	Duration time.Duration // 0 if unknown
	URL      string        // of what is loaded, as the renderer says
}

// instance is the one every command speaks of: a renderer that plays several
// things at once is not served.
var instance = arg{"InstanceID", "0"}

// Accepts returns what the renderer says it can play, as MIME types in lower
// case, such as "video/mp4". "*" in it means anything.
func (r *Renderer) Accepts(ctx context.Context) ([]string, error) {
	res, err := r.call(ctx, r.manager, "GetProtocolInfo")
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, info := range strings.Split(res.value("Sink"), ",") {
		p := strings.SplitN(strings.TrimSpace(info), ":", 4)
		if len(p) != 4 || p[0] != "http-get" && p[0] != "*" {
			continue
		}
		mime := strings.ToLower(clean(p[2]))
		if !seen[mime] && len(out) < maxPage {
			seen[mime] = true
			out = append(out, mime)
		}
	}
	return out, nil
}

// family is one name for the MIME types that name the same kind of file.
func family(mime string) string {
	switch mime {
	case "video/quicktime", "video/x-m4v":
		return "video/mp4"
	case "video/x-mkv", "video/mkv", "video/matroska":
		return "video/x-matroska"
	case "video/avi", "video/msvideo":
		return "video/x-msvideo"
	case "audio/mp3", "audio/x-mpeg":
		return "audio/mpeg"
	case "audio/x-flac":
		return "audio/flac"
	case "audio/x-wav":
		return "audio/wav"
	}
	return mime
}

func accepts(list []string, mime string) bool {
	major, _, _ := strings.Cut(mime, "/")
	return slices.ContainsFunc(list, func(a string) bool {
		return a == "*" || family(a) == family(mime) || a == major+"/*"
	})
}

// Load gives the renderer an entry to play, with its subtitles, and stops what
// it played. It takes the first of e.Media that the renderer says it accepts,
// and else the best, as many a TV plays more than it says. The error of one
// that refuses the file matches ErrUnsupported. Call Play afterwards.
//
// For a file that no server lists, make an Entry with a Title, a Kind and one
// Resource with its URL and MIME; the renderer must be able to reach the URL.
func (r *Renderer) Load(ctx context.Context, e Entry) error {
	if len(e.Media) == 0 {
		return fmt.Errorf("%w: %q has no file", ErrUnsupported, e.Title)
	}
	// A renderer that can't say what it plays is given the best.
	list, _ := r.Accepts(ctx)
	if ctx.Err() != nil {
		return fmt.Errorf("dlna: %w", ctx.Err())
	}
	i := max(0, slices.IndexFunc(e.Media, func(m Resource) bool { return accepts(list, m.MIME) }))
	// Many don't take a new file while they play one.
	_, _ = r.call(ctx, r.transport, "Stop", instance)
	_, err := r.call(ctx, r.transport, "SetAVTransportURI", instance,
		arg{"CurrentURI", e.Media[i].URL}, arg{"CurrentURIMetaData", metadata(e, e.Media[i])})
	return err
}

// metadata describes an entry in DIDL-Lite, which many renderers need for the
// title and for subtitles, and some to play at all.
func metadata(e Entry, m Resource) string {
	class := e.Class
	if class == "" {
		switch e.Kind {
		case Audio:
			class = "object.item.audioItem"
		case Image:
			class = "object.item.imageItem"
		default:
			class = "object.item.videoItem"
		}
	}
	info := m.ProtocolInfo
	if info == "" {
		mime := m.MIME
		if mime == "" {
			mime = "*"
		}
		info = "http-get:*:" + mime + ":*"
	}
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/">`)
	fmt.Fprintf(&b, `<item id="%s" parentID="-1" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class>`,
		escape(orDash(e.ID)), escape(e.Title), escape(class))
	if e.Cover != "" {
		fmt.Fprintf(&b, `<upnp:albumArtURI>%s</upnp:albumArtURI>`, escape(e.Cover))
	}
	fmt.Fprintf(&b, `<res protocolInfo="%s"`, escape(info))
	if m.Duration > 0 {
		fmt.Fprintf(&b, ` duration="%s"`, formatDuration(m.Duration))
	}
	if m.Size > 0 {
		fmt.Fprintf(&b, ` size="%d"`, m.Size)
	}
	fmt.Fprintf(&b, `>%s</res>`, escape(m.URL))
	for i, s := range e.Subtitles {
		mime := s.MIME
		if mime == "" {
			mime = "text/srt"
		}
		if i == 0 {
			fmt.Fprintf(&b, `<sec:CaptionInfoEx sec:type="srt">%s</sec:CaptionInfoEx>`, escape(s.URL))
		}
		fmt.Fprintf(&b, `<res protocolInfo="http-get:*:%s:*">%s</res>`, escape(mime), escape(s.URL))
	}
	b.WriteString(`</item></DIDL-Lite>`)
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Play starts or goes on playing.
func (r *Renderer) Play(ctx context.Context) error {
	_, err := r.call(ctx, r.transport, "Play", instance, arg{"Speed", "1"})
	return err
}

// Pause holds the playing. Not every renderer can.
func (r *Renderer) Pause(ctx context.Context) error {
	_, err := r.call(ctx, r.transport, "Pause", instance)
	return err
}

// Stop ends the playing.
func (r *Renderer) Stop(ctx context.Context) error {
	_, err := r.call(ctx, r.transport, "Stop", instance)
	return err
}

// Seek goes to a time from the start, to the second. Most renderers only can
// while they play or pause.
func (r *Renderer) Seek(ctx context.Context, t time.Duration) error {
	_, err := r.call(ctx, r.transport, "Seek", instance,
		arg{"Unit", "REL_TIME"}, arg{"Target", formatDuration(t)})
	return err
}

// Status asks what the renderer is doing.
func (r *Renderer) Status(ctx context.Context) (Status, error) {
	res, err := r.call(ctx, r.transport, "GetTransportInfo", instance)
	if err != nil {
		return Status{}, err
	}
	var s Status
	switch res.value("CurrentTransportState") {
	case "NO_MEDIA_PRESENT":
		s.State = Empty
	case "STOPPED":
		s.State = Stopped
	case "TRANSITIONING":
		s.State = Loading
	case "PLAYING":
		s.State = Playing
	case "PAUSED_PLAYBACK", "PAUSED_RECORDING":
		s.State = Paused
	}
	res, err = r.call(ctx, r.transport, "GetPositionInfo", instance)
	if err != nil {
		return Status{}, err
	}
	s.Position = parseDuration(res.value("RelTime"))
	s.Duration = parseDuration(res.value("TrackDuration"))
	s.URL = clean(res.value("TrackURI"))
	return s, nil
}

var master = arg{"Channel", "Master"}

// volumeMax asks once for the largest volume that the renderer takes, which is
// 100 for nearly all.
func (r *Renderer) volumeMax(ctx context.Context) int {
	r.mu.Lock()
	m := r.volume
	r.mu.Unlock()
	if m > 0 {
		return m
	}
	m = 100
	if r.rendering.scpd != "" {
		data, err := get(ctx, r.own, r.rendering.scpd, maxDescription)
		if err != nil {
			return m // asked again the next time
		}
		if doc, err := parseXML(data); err == nil {
			if table := doc.child("serviceStateTable"); table != nil {
				for _, v := range table.kids {
					if v.value("name") != "Volume" {
						continue
					}
					if n := number(v.child("allowedValueRange").value("maximum")); n > 0 && n <= 0xffff {
						m = int(n)
					}
				}
			}
		}
	}
	r.mu.Lock()
	r.volume = m
	r.mu.Unlock()
	return m
}

// Volume returns the loudness from 0 to 1.
func (r *Renderer) Volume(ctx context.Context) (float64, error) {
	top := r.volumeMax(ctx)
	res, err := r.call(ctx, r.rendering, "GetVolume", instance, master)
	if err != nil {
		return 0, err
	}
	return min(float64(number(res.value("CurrentVolume")))/float64(top), 1), nil
}

// SetVolume sets the loudness, from 0 to 1.
func (r *Renderer) SetVolume(ctx context.Context, v float64) error {
	if !(v > 0) { // also not a number
		v = 0
	}
	v = min(v, 1)
	n := int(v*float64(r.volumeMax(ctx)) + 0.5)
	_, err := r.call(ctx, r.rendering, "SetVolume", instance, master, arg{"DesiredVolume", strconv.Itoa(n)})
	return err
}

// Muted reports whether the sound is off.
func (r *Renderer) Muted(ctx context.Context) (bool, error) {
	res, err := r.call(ctx, r.rendering, "GetMute", instance, master)
	if err != nil {
		return false, err
	}
	v := strings.ToLower(res.value("CurrentMute"))
	return v == "1" || v == "true" || v == "yes", nil
}

// SetMuted turns the sound off or on.
func (r *Renderer) SetMuted(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := r.call(ctx, r.rendering, "SetMute", instance, master, arg{"DesiredMute", v})
	return err
}
