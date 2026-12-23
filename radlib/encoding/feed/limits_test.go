package feed

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestFeedMediaContentLinear checks that de-duplicating Media RSS
// content against an item's enclosures is linear (#552): 80,000
// media:content elements took 31 s with the old slice scan.
func TestFeedMediaContentLinear(t *testing.T) {
	limit := 3 * time.Second
	if testutil.RaceEnabled {
		limit = 15 * time.Second // 3.1 s on a loaded linux-amd64 -race runner
	}
	for _, n := range []int{20000, 80000} {
		var b strings.Builder
		b.WriteString(`<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><item>`)
		b.WriteString(`<enclosure url="https://example.com/0" type="audio/mpeg"/>`)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, `<media:content url="https://example.com/%d"/>`, i)
		}
		b.WriteString(`</item></channel></rss>`)
		st := time.Now()
		f, err := Parse([]byte(b.String()), &Options{MaxPerItem: -1})
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Since(st); d > limit {
			t.Errorf("n=%d (%d bytes): Parse took %v", n, b.Len(), d)
		}
		if got := len(f.Items[0].Enclosures); got != n {
			t.Errorf("n=%d: %d enclosures, want %d (the enclosure and media:content 0 are one)", n, got, n)
		}
	}
}

// TestFeedMaxPerItem checks the per-item list limit (#552) for every
// format: MaxItems does not bound the lists of one item.
func TestFeedMaxPerItem(t *testing.T) {
	rep := func(f string, n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, f, i)
		}
		return b.String()
	}
	docs := map[string]func(n int) string{
		"rss enclosures": func(n int) string {
			return `<rss version="2.0"><channel><item>` + rep(`<enclosure url="https://e.example/%d"/>`, n) + `</item></channel></rss>`
		},
		"media content": func(n int) string {
			return `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><item>` + rep(`<media:content url="https://e.example/%d"/>`, n) + `</item></channel></rss>`
		},
		"rss categories": func(n int) string {
			return `<rss version="2.0"><channel><item>` + rep(`<category>c%d</category>`, n) + `</item></channel></rss>`
		},
		"rss feed categories": func(n int) string {
			return `<rss version="2.0"><channel>` + rep(`<category>c%d</category>`, n) + `</channel></rss>`
		},
		"atom authors": func(n int) string {
			return `<feed xmlns="http://www.w3.org/2005/Atom"><entry>` + rep(`<author><name>a%d</name></author>`, n) + `</entry></feed>`
		},
		"atom enclosures": func(n int) string {
			return `<feed xmlns="http://www.w3.org/2005/Atom"><entry>` + rep(`<link rel="enclosure" href="https://e.example/%d"/>`, n) + `</entry></feed>`
		},
		"json attachments": func(n int) string {
			return `{"version":"https://jsonfeed.org/version/1.1","title":"t","items":[{"id":"1","attachments":[` +
				strings.TrimSuffix(rep(`{"url":"https://e.example/%d","mime_type":"audio/mpeg"},`, n), ",") + `]}]}`
		},
		"json tags": func(n int) string {
			return `{"version":"https://jsonfeed.org/version/1.1","title":"t","items":[{"id":"1","tags":[` +
				strings.TrimSuffix(rep(`"t%d",`, n), ",") + `]}]}`
		},
	}
	for name, doc := range docs {
		if _, err := Parse([]byte(doc(10)), &Options{MaxPerItem: 10}); err != nil {
			t.Errorf("%s: at the limit: %v", name, err)
		}
		if _, err := Parse([]byte(doc(11)), &Options{MaxPerItem: 10}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: over the limit: %v", name, err)
		}
		if _, err := Parse([]byte(doc(DefaultMaxPerItem+1)), nil); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: over the default: %v", name, err)
		}
		if _, err := Parse([]byte(doc(DefaultMaxPerItem+1)), &Options{MaxPerItem: -1}); err != nil {
			t.Errorf("%s: no limit: %v", name, err)
		}
	}
}
