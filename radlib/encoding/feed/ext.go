package feed

import (
	"html"
	"math"
	"strconv"
	"strings"
	"time"
)

// feedExt reads the iTunes and Podcasting 2.0 channel tags of n (an
// RSS channel or Atom feed) into f.
func feedExt(c *ctx, f *Feed, n *node) {
	p := &Podcast{}
	seen := false
	var itunesImage, itunesSummary, itunesSubtitle string
	for _, k := range n.elems() {
		switch k.ns {
		case nsItunes:
			seen = true
			switch strings.ToLower(k.local) {
			case "author":
				p.Author = k.plain()
			case "owner":
				p.Owner = Person{Name: k.childText(nsItunes, "name"), Email: k.childText(nsItunes, "email")}
			case "category":
				if cat := (Category{Name: k.attr("text")}); cat.Name != "" {
					for _, s := range k.elems() {
						if s.ns == nsItunes && s.local == "category" {
							if t := s.attr("text"); t != "" {
								cat.Sub = append(cat.Sub, t)
							}
						}
					}
					p.Categories = append(p.Categories, cat)
				}
			case "explicit":
				p.Explicit = isExplicit(k.plain())
			case "type":
				p.Type = strings.ToLower(k.plain())
			case "block":
				p.Block = isYes(k.plain())
			case "complete":
				p.Complete = isYes(k.plain())
			case "new-feed-url":
				p.NewFeedURL = c.url(k, k.plain())
			case "image":
				itunesImage = imageHref(k)
			case "summary":
				itunesSummary = k.plain()
			case "subtitle":
				itunesSubtitle = k.plain()
			}
		case nsPodcast:
			seen = true
			switch k.local {
			case "guid":
				p.GUID = k.plain()
			case "locked":
				p.Locked = isYes(k.plain())
				p.LockOwner = k.attr("owner")
			case "medium":
				p.Medium = k.plain()
			case "funding":
				if u := k.attr("url"); u != "" {
					p.Funding = append(p.Funding, Funding{URL: c.url(k, u), Text: k.plain()})
				}
			}
		}
	}
	if itunesImage != "" {
		// Podcast cover art is the itunes:image: square and at least
		// 1400 pixels, where an RSS image is at most 144 wide.
		f.Image = &Image{URL: c.url(n, itunesImage)}
	}
	if f.Description == "" {
		f.Description = itunesSummary
	}
	if f.Description == "" {
		f.Description = itunesSubtitle
	}
	if len(f.Authors) == 0 && p.Author != "" {
		f.Authors = []Person{{Name: p.Author}}
	}
	if seen {
		f.Podcast = p
	}
}

// itemExt reads the iTunes, Podcasting 2.0 and Media RSS tags of n (an
// RSS item or Atom entry) into it.
func itemExt(c *ctx, it *Item, n *node) {
	e := &Episode{}
	seen := false
	var author, summary string
	var thumb *Image
	var encURLs map[string]struct{} // it.Enclosures' URLs, made on first media:content
	var media func(m *node)
	media = func(m *node) {
		for _, k := range m.elems() {
			if k.ns != nsMedia {
				continue
			}
			switch k.local {
			case "group":
				media(k)
			case "content":
				if u := k.attr("url"); u != "" {
					u = c.url(k, u)
					// A set, not a scan of it.Enclosures: one item
					// with n media:content was n² (#552).
					if encURLs == nil {
						encURLs = make(map[string]struct{}, len(it.Enclosures)+1)
						for _, en := range it.Enclosures {
							encURLs[en.URL] = struct{}{}
						}
					}
					if _, dup := encURLs[u]; !dup {
						encURLs[u] = struct{}{}
						it.Enclosures = append(it.Enclosures, Enclosure{
							URL: u, Type: k.attr("type"), Length: atoi64(k.attr("fileSize")),
							Duration: parseDuration(k.attr("duration")),
						})
					}
				}
				media(k)
			case "thumbnail":
				if u := k.attr("url"); u != "" && thumb == nil {
					thumb = &Image{URL: c.url(k, u), Width: atoi(k.attr("width")), Height: atoi(k.attr("height"))}
				}
			case "description":
				if summary == "" {
					if strings.EqualFold(k.attr("type"), "html") {
						summary = strings.TrimSpace(k.rawText())
					} else {
						summary = html.EscapeString(strings.TrimSpace(k.rawText()))
					}
				}
			case "title":
				if it.Title == "" {
					it.Title = k.plain()
				}
			}
		}
	}
	for _, k := range n.elems() {
		switch k.ns {
		case nsItunes:
			seen = true
			switch strings.ToLower(k.local) {
			case "duration":
				it.Duration = parseDuration(k.plain())
			case "image":
				if u := imageHref(k); u != "" {
					it.Image = &Image{URL: c.url(k, u)}
				}
			case "title":
				e.Title = k.plain()
			case "season":
				e.Season = atoi(k.plain())
			case "episode":
				e.Number = atoi(k.plain())
			case "episodetype":
				e.Type = strings.ToLower(k.plain())
			case "explicit":
				e.Explicit = isExplicit(k.plain())
			case "block":
				e.Block = isYes(k.plain())
			case "author":
				author = k.plain()
			case "summary":
				if summary == "" {
					summary = html.EscapeString(strings.TrimSpace(k.rawText()))
				}
			}
		case nsPodcast:
			seen = true
			switch k.local {
			case "season":
				if e.Season == 0 {
					e.Season = atoi(k.plain())
				}
			case "episode":
				if e.Number == 0 {
					s := k.plain()
					if i := strings.IndexByte(s, '.'); i >= 0 {
						s = s[:i]
					}
					e.Number = atoi(s)
				}
			case "chapters":
				if u := k.attr("url"); u != "" {
					e.Chapters = append(e.Chapters, Chapters{URL: c.url(k, u), Type: k.attr("type")})
				}
			case "transcript":
				if u := k.attr("url"); u != "" {
					e.Transcripts = append(e.Transcripts, Transcript{
						URL: c.url(k, u), Type: k.attr("type"),
						Language: k.attr("language"), Rel: k.attr("rel"),
					})
				}
			}
		}
	}
	media(n)
	if it.Image == nil {
		it.Image = thumb
	}
	if it.Summary == "" {
		it.Summary = summary
	}
	if len(it.Authors) == 0 && author != "" {
		it.Authors = []Person{{Name: author}}
	}
	if it.Duration == 0 && len(it.Enclosures) > 0 {
		it.Duration = it.Enclosures[0].Duration
	}
	if seen {
		it.Podcast = e
	}
}

// imageHref returns an itunes:image's URL: the href attribute, or the
// text of feeds that get it wrong.
func imageHref(n *node) string {
	if u := n.attr("href"); u != "" {
		return u
	}
	if u := n.attr("url"); u != "" {
		return u
	}
	return strings.TrimSpace(n.rawText())
}

func isYes(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true":
		return true
	}
	return false
}

func isExplicit(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true", "explicit":
		return true
	}
	return false
}

// maxDurationSeconds keeps durations far from time.Duration overflow:
// 100 000 hours.
const maxDurationSeconds = 360e6

// parseDuration reads an itunes:duration: seconds ("3600", "3600.5"),
// "MM:SS" or "HH:MM:SS", with an optional fraction. It returns 0 for
// anything else.
func parseDuration(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0
	}
	var total float64
	for i, p := range parts {
		var v float64
		if i == len(parts)-1 {
			f, err := strconv.ParseFloat(p, 64)
			if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) || strings.ContainsAny(p, "eExXpP_") {
				return 0
			}
			v = f
		} else {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || strings.HasPrefix(p, "+") {
				return 0
			}
			v = float64(n)
		}
		if total > maxDurationSeconds {
			return 0
		}
		total = total*60 + v
	}
	if total > maxDurationSeconds {
		return 0
	}
	return time.Duration(total * float64(time.Second)).Round(time.Millisecond)
}
