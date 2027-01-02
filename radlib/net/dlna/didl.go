package dlna

import (
	"cmp"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind says what an Entry is.
type Kind uint8

// The kinds of entries.
const (
	Other Kind = iota
	Folder
	Video
	Audio
	Image
)

// Entry is a folder, film, song or picture of a server.
type Entry struct {
	ID       string // for Browse, if it is a folder, and for Entry
	ParentID string
	Title    string
	Class    string // UPnP's, such as "object.item.videoItem.movie"
	Kind     Kind
	Children int // of a folder; -1 if the server doesn't say

	// What the server knows of it; any may be empty.
	Creator, Artist, Album, Genre string
	Date                          string // as written, mostly YYYY-MM-DD
	Description                   string
	Track                         int // its number on an album or in a season

	Cover     string     // the address of a picture for it
	Media     []Resource // the ways to get it, the best first
	Subtitles []Subtitle
}

// Duration returns the length of a film or song, or 0 if unknown.
func (e Entry) Duration() time.Duration {
	for _, r := range e.Media {
		if r.Duration > 0 {
			return r.Duration
		}
	}
	return 0
}

// Resource is one form of an entry's file.
type Resource struct {
	URL          string
	MIME         string // such as "video/x-matroska"
	ProtocolInfo string // UPnP's description of it, which renderers match
	Size         int64  // in bytes; 0 if unknown
	Duration     time.Duration
	Width        int
	Height       int
	SampleRate   int // of the sound, in Hz
	Channels     int
	// Converted means that the server re-encodes the file on the way, which
	// loses quality and mostly seeking.
	Converted bool
}

// Subtitle is a subtitle file beside a film.
type Subtitle struct {
	URL  string
	MIME string // may be empty
}

const (
	maxEntries   = maxPage
	maxResources = 32
)

// entries reads a DIDL-Lite document, which a server puts as text inside its
// answer. read is how many folders and items of it were gone through, the ones
// that are left out too.
func (s *Server) entries(base *url.URL, didl string) (out []Entry, read int, err error) {
	if strings.TrimSpace(didl) == "" {
		return nil, 0, nil
	}
	doc, err := parseXML([]byte(didl))
	if err != nil {
		return nil, 0, err
	}
	for _, n := range doc.kids {
		if n.name != "container" && n.name != "item" {
			continue
		}
		if len(out) == maxEntries {
			break // the rest is for the next part
		}
		read++
		// An ID goes back to the server as it is, so it isn't cleaned.
		id := n.at("id")
		if id == "" || len(id) > maxAddress {
			continue
		}
		out = append(out, s.entry(base, n, id))
	}
	return out, read, nil
}

func (s *Server) entry(base *url.URL, n *node, id string) Entry {
	e := Entry{
		ID:       id,
		ParentID: n.at("parentID"),
		Title:    clean(n.value("title")),
		Class:    clean(n.value("class")),
		Creator:  clean(n.value("creator")),
		Artist:   clean(n.value("artist")),
		Album:    clean(n.value("album")),
		Genre:    clean(n.value("genre")),
		Date:     clean(n.value("date")),
		Children: -1,
	}
	e.Description = clean(cmp.Or(n.value("longDescription"), n.value("description")))
	e.Track = int(min(number(cmp.Or(n.value("originalTrackNumber"), n.value("episodeNumber"))), 1<<30))
	switch {
	case n.name == "container":
		e.Kind = Folder
		if c := n.at("childCount"); c != "" {
			e.Children = int(min(number(c), 1<<30))
		}
	case strings.HasPrefix(e.Class, "object.item.videoItem"):
		e.Kind = Video
	case strings.HasPrefix(e.Class, "object.item.audioItem"):
		e.Kind = Audio
	case strings.HasPrefix(e.Class, "object.item.imageItem"):
		e.Kind = Image
	}

	address := func(ref string) string { return s.guard.address(base, ref, false) }
	subtitles := func(ref, mime string) {
		u := address(ref)
		if u == "" || len(e.Subtitles) == maxResources ||
			slices.ContainsFunc(e.Subtitles, func(t Subtitle) bool { return t.URL == u }) {
			return
		}
		e.Subtitles = append(e.Subtitles, Subtitle{URL: u, MIME: clean(mime)})
	}
	var thumbnail string
	for _, k := range n.kids {
		switch k.name {
		case "albumArtURI":
			if e.Cover == "" {
				e.Cover = address(string(k.text))
			}
		case "CaptionInfoEx", "CaptionInfo": // Samsung's
			subtitles(string(k.text), "")
		case "res":
			// PacketVideo's way, which several servers have taken up.
			if ref := k.at("subtitleFileUri"); ref != "" {
				subtitles(ref, "")
			}
			r := resource(k)
			if r.URL = address(r.URL); r.URL == "" {
				continue
			}
			switch {
			case isSubtitle(r.MIME, r.URL):
				subtitles(r.URL, r.MIME)
			case strings.HasPrefix(r.MIME, "image/") && e.Kind != Image:
				thumbnail = r.URL
			case strings.HasPrefix(r.MIME, "image/") && strings.Contains(r.ProtocolInfo, "_TN"):
				thumbnail = r.URL
			case len(e.Media) < maxResources:
				e.Media = append(e.Media, r)
			}
		}
	}
	e.Cover = cmp.Or(e.Cover, thumbnail)
	// The original before a converted form, then the larger picture.
	slices.SortStableFunc(e.Media, func(a, b Resource) int {
		if a.Converted != b.Converted {
			if a.Converted {
				return 1
			}
			return -1
		}
		return cmp.Compare(int64(b.Width)*int64(b.Height), int64(a.Width)*int64(a.Height))
	})
	return e
}

func resource(n *node) Resource {
	r := Resource{
		URL:          strings.TrimSpace(string(n.text)),
		ProtocolInfo: clean(n.at("protocolInfo")),
		Size:         number(n.at("size")),
		Duration:     parseDuration(n.at("duration")),
		SampleRate:   int(min(number(n.at("sampleFrequency")), 1<<30)),
		Channels:     int(min(number(n.at("nrAudioChannels")), 1<<10)),
	}
	// protocol:network:type:extras
	if p := strings.SplitN(r.ProtocolInfo, ":", 4); len(p) == 4 {
		r.MIME = strings.ToLower(p[2])
		for _, x := range strings.Split(p[3], ";") {
			if strings.TrimSpace(x) == "DLNA.ORG_CI=1" {
				r.Converted = true
			}
		}
	}
	if w, h, ok := strings.Cut(n.at("resolution"), "x"); ok {
		r.Width, r.Height = int(min(number(w), 1<<20)), int(min(number(h), 1<<20))
	}
	return r
}

func isSubtitle(mime, address string) bool {
	switch mime {
	case "text/srt", "text/vtt", "text/ssa", "text/ass", "text/x-ssa", "text/x-ass", "text/x-srt",
		"application/x-srt", "application/x-subrip", "application/x-ass", "smi/caption", "application/smil":
		return true
	}
	if strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "image/") {
		return false
	}
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".srt", ".vtt", ".ass", ".ssa", ".smi", ".sub":
		return true
	}
	return false
}

// parseDuration reads UPnP's H+:MM:SS[.F+], also F0/F1 for the fraction. What
// it can't read is 0.
func parseDuration(s string) time.Duration {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 3 {
		return 0
	}
	h, err1 := strconv.ParseUint(parts[0], 10, 32)
	m, err2 := strconv.ParseUint(parts[1], 10, 32)
	whole, fraction, _ := strings.Cut(parts[2], ".")
	sec, err3 := strconv.ParseUint(whole, 10, 32)
	if err1 != nil || err2 != nil || err3 != nil || h > 100_000 || m > 59 || sec > 59 {
		return 0
	}
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
	if num, den, ok := strings.Cut(fraction, "/"); ok {
		n, err1 := strconv.ParseUint(num, 10, 32)
		q, err2 := strconv.ParseUint(den, 10, 32)
		if err1 == nil && err2 == nil && q > 0 && n < q {
			d += time.Duration(float64(n) / float64(q) * float64(time.Second))
		}
	} else if fraction != "" && strings.Trim(fraction, "0123456789") == "" {
		f, _ := strconv.ParseFloat("0."+fraction, 64)
		d += time.Duration(f * float64(time.Second))
	}
	return d
}

func formatDuration(d time.Duration) string {
	d = max(d, 0)
	s := int64(d / time.Second)
	return strconv.FormatInt(s/3600, 10) + ":" + two(s/60%60) + ":" + two(s%60)
}

func two(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}
