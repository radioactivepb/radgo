package feed

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

func feedTestSeeds(f *testing.F) {
	files, _ := filepath.Glob("testdata/*")
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte(`<rss><channel><item><description>a<b>c</b><![CDATA[d]]>&amp;</description></item></channel></rss>`))
	f.Add([]byte(`<feed xmlns="http://www.w3.org/2005/Atom" xml:base="../x/"><entry><content type="xhtml"><div><p>x</p></div></content></entry></feed>`))
	f.Add([]byte(`{"version":"https://jsonfeed.org/version/1","items":[{"id":1,"attachments":[{"url":"a","size_in_bytes":"1e400"}]}]}`))
}

func FuzzParse(f *testing.F) {
	feedTestSeeds(f)
	opt := &Options{MaxSize: 1 << 16, MaxItems: 50, MaxDepth: 20, BaseURL: "https://example.com/a/feed"}
	f.Fuzz(func(t *testing.T, b []byte) {
		fd, err := Parse(b, opt)
		if err != nil {
			return
		}
		if len(fd.Items) > opt.MaxItems {
			t.Fatalf("%d items over the limit", len(fd.Items))
		}
		for _, it := range fd.Items {
			for _, s := range []string{it.Title, it.Summary, it.Content, it.Link} {
				if !utf8.ValidString(s) {
					t.Fatalf("invalid UTF-8 %q", s)
				}
			}
			if it.Duration < 0 {
				t.Fatalf("negative duration %v", it.Duration)
			}
			_ = it.Key()
		}
	})
}

func FuzzParseOPML(f *testing.F) {
	feedTestSeeds(f)
	opt := &Options{MaxSize: 1 << 16, MaxItems: 100, MaxDepth: 20}
	f.Fuzz(func(t *testing.T, b []byte) {
		o, err := ParseOPML(b, opt)
		if err != nil {
			if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrFormat) && len(err.Error()) == 0 {
				t.Fatal("empty error")
			}
			return
		}
		// What was read writes back and reads again the same, apart
		// from Text, which WriteTo fills in.
		var buf bytes.Buffer
		if _, err := o.WriteTo(&buf); err != nil {
			t.Fatal(err)
		}
		o2, err := ParseOPML(buf.Bytes(), &Options{MaxDepth: 30, MaxItems: 100})
		if err != nil {
			t.Fatalf("re-read: %v\n%s", err, buf.Bytes())
		}
		if len(o2.Feeds()) != len(o.Feeds()) {
			t.Fatalf("round trip: %d feeds, then %d", len(o.Feeds()), len(o2.Feeds()))
		}
	})
}

func FuzzParseDate(f *testing.F) {
	for _, s := range []string{"Fri, 18 Dec 2026 09:30:00 GMT", "2026-12-18T09:30:00.5+02:00", "18 Dec 26 09:30 GMT+2", "Sept. 3 2026"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ParseDate(s)
		parseDuration(s)
	})
}
