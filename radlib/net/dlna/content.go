package dlna

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"iter"
	"net/url"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// Server is a media server.
type Server struct {
	Device
	content service
}

// Page is a part of a folder or of a search.
type Page struct {
	Entries []Entry
	Total   int // of all parts; 0 if the server doesn't say
	// Next is where the following part starts. That is not always the start
	// plus the number of entries: one with no usable ID is left out.
	Next int
}

const (
	pageSize = 200
	maxPage  = 1000
	maxAll   = 200_000 // entries of one folder that All goes through
)

// root is the ID of the top folder.
const root = "0"

// Browse lists count entries of a folder from start on. An empty id is the top
// folder. Zero count means 200; more than 1000 are not asked for at once. A
// server may give fewer than asked for, so go on at the page's Next until it
// is no further than where you asked.
func (s *Server) Browse(ctx context.Context, id string, start, count int) (Page, error) {
	if id == "" {
		id = root
	}
	return s.list(ctx, "Browse", start, count,
		arg{"ObjectID", id}, arg{"BrowseFlag", "BrowseDirectChildren"})
}

// All goes through all entries of a folder, asking for them page by page. An
// error ends it.
func (s *Server) All(ctx context.Context, id string) iter.Seq2[Entry, error] {
	return func(yield func(Entry, error) bool) {
		for start := 0; start < maxAll; {
			p, err := s.Browse(ctx, id, start, 0)
			if err != nil {
				yield(Entry{}, err)
				return
			}
			for _, e := range p.Entries {
				if !yield(e, nil) {
					return
				}
			}
			if p.Next <= start || p.Total > 0 && p.Next >= p.Total {
				return
			}
			start = p.Next
		}
		yield(Entry{}, fmt.Errorf("%w: a folder of more than %d entries", ErrTooLarge, maxAll))
	}
}

// Entry returns one entry by its ID, as it is now. The error matches
// fs.ErrNotExist if the server has none of that ID.
func (s *Server) Entry(ctx context.Context, id string) (Entry, error) {
	if id == "" {
		id = root
	}
	p, err := s.list(ctx, "Browse", 0, 1, arg{"ObjectID", id}, arg{"BrowseFlag", "BrowseMetadata"})
	if err != nil {
		return Entry{}, err
	}
	if len(p.Entries) == 0 {
		return Entry{}, fmt.Errorf("dlna: Browse: %s gives nothing for %q: %w", s.Name, id, fs.ErrNotExist)
	}
	return p.Entries[0], nil
}

// Search lists what is in a folder, and in those inside it, that fits
// criteria, which are in UPnP's own language, such as TitleContains gives:
//
//	upnp:class derivedfrom "object.item.videoItem" and dc:title contains "moon"
//
// start, count and the page are as in Browse. The error matches ErrUnsupported if the
// server can't search.
func (s *Server) Search(ctx context.Context, id, criteria string, start, count int) (Page, error) {
	if id == "" {
		id = root
	}
	return s.list(ctx, "Search", start, count, arg{"ContainerID", id}, arg{"SearchCriteria", criteria})
}

// TitleContains is the criterion for Search of a title that has text in it.
func TitleContains(text string) string {
	return `dc:title contains "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// list sends Browse or Search, whose arguments begin differently.
func (s *Server) list(ctx context.Context, action string, start, count int, first ...arg) (Page, error) {
	if start < 0 {
		start = 0
	}
	if count <= 0 {
		count = pageSize
	}
	count = min(count, maxPage)
	args := append(first, arg{"Filter", "*"}, arg{"StartingIndex", strconv.Itoa(start)},
		arg{"RequestedCount", strconv.Itoa(count)}, arg{"SortCriteria", ""})
	r, err := s.call(ctx, s.content, action, args...)
	if err != nil {
		return Page{}, err
	}
	base, _ := url.Parse(s.content.control)
	entries, read, err := s.entries(base, r.value("Result"))
	if err != nil {
		return Page{}, err
	}
	total := int(min(number(r.value("TotalMatches")), 1<<30))
	if read > 0 && total < start+read {
		total = 0 // MiniDLNA says 0 for its top folder
	}
	return Page{Entries: entries, Total: total, Next: start + read}, nil
}

const maxSubtitles = 8 << 20

// Subtitles reads and parses a subtitle file, for the player's AddSubtitles.
// The formats are those of media/subtitle's Parse: SRT, WebVTT, ASS and
// TTML.
func (s *Server) Subtitles(ctx context.Context, sub Subtitle) (*subtitle.Script, error) {
	data, err := s.Fetch(ctx, sub.URL, maxSubtitles)
	if err != nil {
		return nil, err
	}
	script, err := subtitle.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("dlna: %w", err)
	}
	return script, nil
}
