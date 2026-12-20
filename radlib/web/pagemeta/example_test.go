package pagemeta_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/pagemeta"
)

func ExampleParse() {
	const page = `<!doctype html><html><head>
<title>Episode 12 | The Show</title>
<meta property="og:title" content="Episode 12: Pure Go">
<meta property="og:image" content="/art/12.jpg">
<meta property="og:image:width" content="1200">
<link rel="alternate" type="application/rss+xml" title="The Show" href="/feed.rss">
</head><body>...`
	base, _ := url.Parse("https://show.example/episodes/12")
	p, err := pagemeta.Parse(strings.NewReader(page), base, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Title)
	fmt.Println(p.Image().URL, p.Image().Width)
	for _, f := range p.Feeds {
		fmt.Println(f.Title, f.URL)
	}
	// Output:
	// Episode 12: Pure Go
	// https://show.example/art/12.jpg 1200
	// The Show https://show.example/feed.rss
}

func ExamplePage_BestIcon() {
	const page = `<link rel=icon href=/fav-16.png sizes=16x16>
<link rel=icon href=/fav-32.png sizes=32x32>
<link rel=apple-touch-icon href=/touch.png sizes=180x180>`
	base, _ := url.Parse("https://example.com/")
	p, _ := pagemeta.Parse(strings.NewReader(page), base, nil)
	for _, px := range []int{16, 24, 64} {
		icon, _ := p.BestIcon(px)
		fmt.Println(px, icon.URL)
	}
	// Output:
	// 16 https://example.com/fav-16.png
	// 24 https://example.com/fav-32.png
	// 64 https://example.com/touch.png
}

func ExampleFetch() {
	// A local server stands in for the web site.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<title>Notes</title><meta name=description content="Short notes."><body>`)
	}))
	defer srv.Close()

	p, err := pagemeta.Fetch(context.Background(), srv.URL, &pagemeta.Options{Client: srv.Client()})
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Title, "-", p.Description)
	icon, _ := p.BestIcon(32)
	fmt.Println(icon.Rel, strings.TrimPrefix(icon.URL, srv.URL))
	// Output:
	// Notes - Short notes.
	// fallback /favicon.ico
}
