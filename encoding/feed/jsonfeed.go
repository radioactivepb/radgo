package feed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// jstr is a JSON string that also accepts a number or boolean (some
// feeds write numeric ids); null, objects and arrays give "".
type jstr string

func (s *jstr) UnmarshalJSON(b []byte) error {
	switch {
	case len(b) > 0 && b[0] == '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = jstr(v)
	case string(b) == "null", len(b) > 0 && (b[0] == '{' || b[0] == '['):
		// An object or array where text belongs is ignored.
	default:
		*s = jstr(b)
	}
	return nil
}

// jnum is a JSON number that also accepts a numeric string.
type jnum float64

func (n *jnum) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return nil // ignored, as a missing value
	}
	*n = jnum(f)
	return nil
}

type jsonAuthor struct {
	Name   jstr `json:"name"`
	URL    jstr `json:"url"`
	Avatar jstr `json:"avatar"`
}

type jsonAttachment struct {
	URL      jstr `json:"url"`
	MIMEType jstr `json:"mime_type"`
	Title    jstr `json:"title"`
	Size     jnum `json:"size_in_bytes"`
	Duration jnum `json:"duration_in_seconds"`
}

type jsonItem struct {
	ID            jstr             `json:"id"`
	URL           jstr             `json:"url"`
	ExternalURL   jstr             `json:"external_url"`
	Title         jstr             `json:"title"`
	ContentHTML   jstr             `json:"content_html"`
	ContentText   jstr             `json:"content_text"`
	Summary       jstr             `json:"summary"`
	Image         jstr             `json:"image"`
	BannerImage   jstr             `json:"banner_image"`
	DatePublished jstr             `json:"date_published"`
	DateModified  jstr             `json:"date_modified"`
	Author        *jsonAuthor      `json:"author"`
	Authors       []jsonAuthor     `json:"authors"`
	Tags          []jstr           `json:"tags"`
	Attachments   []jsonAttachment `json:"attachments"`
}

type jsonFeed struct {
	Version     jstr         `json:"version"`
	Title       jstr         `json:"title"`
	HomePageURL jstr         `json:"home_page_url"`
	FeedURL     jstr         `json:"feed_url"`
	Description jstr         `json:"description"`
	NextURL     jstr         `json:"next_url"`
	Icon        jstr         `json:"icon"`
	Favicon     jstr         `json:"favicon"`
	Language    jstr         `json:"language"`
	Author      *jsonAuthor  `json:"author"`
	Authors     []jsonAuthor `json:"authors"`
	Items       []jsonItem   `json:"items"`
}

// jsonDepth returns how deeply objects and arrays nest in data, stopping
// once limit is passed.
func jsonDepth(data []byte, limit int) int {
	depth, maxDepth := 0, 0
	inStr, esc := false, false
	for _, c := range data {
		switch {
		case inStr:
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			depth++
			if depth > maxDepth {
				maxDepth = depth
				if limit >= 0 && maxDepth > limit {
					return maxDepth
				}
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return maxDepth
}

// countItems counts the elements of the top-level "items" array without
// decoding them, so MaxItems is checked before the items are built.
func countItems(data []byte) int {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return 0
	}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return 0
		}
		key, _ := t.(string)
		if key != "items" {
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return 0
			}
			continue
		}
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return 0
		}
		n := 0
		for d.More() {
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return n
			}
			n++
		}
		return n
	}
	return 0
}

func parseJSON(data []byte, l *Options) (*Feed, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if d := jsonDepth(data, l.MaxDepth); over(d, l.MaxDepth) {
		return nil, fmt.Errorf("%w: JSON nested deeper than %d", ErrTooLarge, l.MaxDepth)
	}
	if l.MaxItems >= 0 {
		if err := checkItems(countItems(data), l); err != nil {
			return nil, err
		}
	}
	var j jsonFeed
	if err := json.Unmarshal(data, &j); err != nil {
		var te *json.UnmarshalTypeError
		if !errors.As(err, &te) {
			return nil, fmt.Errorf("feed: JSON: %w", err)
		}
		// A field of the wrong type is skipped; the rest is kept.
	}
	ver := string(j.Version)
	i := strings.Index(ver, "jsonfeed.org/version/")
	if i < 0 {
		return nil, fmt.Errorf("%w: JSON without a JSON Feed version", ErrFormat)
	}
	if err := checkItems(len(j.Items), l); err != nil {
		return nil, err
	}
	base := parseBase(l.BaseURL)
	if base == nil {
		base = parseBase(string(j.FeedURL))
	}
	res := func(s jstr) string { return resolve(base, string(s)) }
	f := &Feed{
		Format:      FormatJSON,
		Version:     strings.TrimRight(ver[i+len("jsonfeed.org/version/"):], "/"),
		Title:       collapse(string(j.Title)),
		Description: strings.TrimSpace(string(j.Description)),
		Link:        res(j.HomePageURL),
		FeedURL:     res(j.FeedURL),
		NextURL:     res(j.NextURL),
		Icon:        res(j.Favicon),
		Language:    strings.TrimSpace(string(j.Language)),
		Authors:     jsonPeople(res, j.Author, j.Authors),
	}
	if u := res(j.Icon); u != "" {
		f.Image = &Image{URL: u}
	}
	for _, ji := range j.Items {
		it := &Item{
			ID:        strings.TrimSpace(string(ji.ID)),
			Title:     collapse(string(ji.Title)),
			Link:      res(ji.URL),
			Published: parseDateOrZero(string(ji.DatePublished)),
			Updated:   parseDateOrZero(string(ji.DateModified)),
			Authors:   jsonPeople(res, ji.Author, ji.Authors),
			Content:   strings.TrimSpace(string(ji.ContentHTML)),
			Summary:   textHTML(string(ji.Summary)),
		}
		if it.Link == "" {
			it.Link = res(ji.ExternalURL)
		}
		if it.Content == "" {
			it.Content = textHTML(string(ji.ContentText))
		}
		if len(it.Authors) == 0 && len(f.Authors) > 0 {
			it.Authors = append([]Person(nil), f.Authors...)
		}
		if u := res(ji.Image); u != "" {
			it.Image = &Image{URL: u}
		} else if u := res(ji.BannerImage); u != "" {
			it.Image = &Image{URL: u}
		}
		for _, t := range ji.Tags {
			if s := collapse(string(t)); s != "" {
				it.Categories = append(it.Categories, s)
			}
		}
		for _, a := range ji.Attachments {
			u := res(a.URL)
			if u == "" {
				continue
			}
			en := Enclosure{URL: u, Type: strings.TrimSpace(string(a.MIMEType)), Title: collapse(string(a.Title))}
			if a.Size < math.MaxInt64/2 {
				en.Length = int64(a.Size)
			}
			if a.Duration < maxDurationSeconds {
				en.Duration = time.Duration(float64(a.Duration) * float64(time.Second)).Round(time.Millisecond)
			}
			it.Enclosures = append(it.Enclosures, en)
		}
		if len(it.Enclosures) > 0 {
			it.Duration = it.Enclosures[0].Duration
		}
		if parseBase(it.Link) != nil {
			it.Base = it.Link
		} else if base != nil {
			it.Base = base.String()
		}
		f.Items = append(f.Items, it)
	}
	return f, nil
}

func jsonPeople(res func(jstr) string, one *jsonAuthor, many []jsonAuthor) []Person {
	if len(many) == 0 && one != nil {
		many = []jsonAuthor{*one}
	}
	var out []Person
	for _, a := range many {
		p := Person{Name: collapse(string(a.Name)), URL: res(a.URL)}
		if strings.HasPrefix(strings.ToLower(p.URL), "mailto:") {
			if u, err := url.Parse(p.URL); err == nil {
				p.Email = u.Opaque
			}
		}
		if p != (Person{}) {
			out = append(out, p)
		}
	}
	return out
}

// textHTML escapes plain text for an HTML field.
func textHTML(s string) string {
	return html.EscapeString(strings.TrimSpace(s))
}
