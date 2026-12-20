package pagemeta

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func pagemetaURL(t testing.TB, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func pagemetaParse(t testing.TB, src, pageURL string) *Page {
	t.Helper()
	var u *url.URL
	if pageURL != "" {
		u = pagemetaURL(t, pageURL)
	}
	p, err := Parse(strings.NewReader(src), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const pagemetaFull = `<!doctype html>
<html><head>
<meta charset=utf-8>
<title>  Doc
 title </title>
<meta name=description content="Plain description">
<meta property="og:title" content="OG title">
<meta property="og:description" content="OG description">
<meta property="og:site_name" content="Example Site">
<meta property="og:type" content="article">
<meta property="og:url" content="https://example.com/og-url">
<meta property="og:image" content="/img/a.png">
<meta property="og:image:secure_url" content="https://example.com/img/a-secure.png">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:image:alt" content="An image">
<meta property="og:image" content="//cdn.example.com/b.jpg">
<meta property="og:image:type" content="image/jpeg">
<meta property="og:video" content="https://example.com/v.mp4">
<meta property="og:video:type" content="video/mp4">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:image" content="/img/tw.png">
<meta name="twitter:player" content="https://example.com/embed/1">
<meta name="twitter:player:width" content="640">
<link rel="canonical" href="/post/1">
<link rel="icon" href="/favicon-32.png" sizes="32x32" type="image/png">
<link rel="shortcut icon" href="/favicon.ico">
<link rel="icon" href="/icon.svg" sizes="any" type="image/svg+xml">
<link rel="apple-touch-icon" href="/apple.png" sizes="180x180">
<link rel="manifest" href="/site.webmanifest">
<link rel="alternate" type="application/rss+xml" title="RSS" href="/feed.xml">
<link rel="alternate" type="application/atom+xml" href="/atom.xml">
<link rel="alternate" type="application/feed+json" href="/feed.json">
<link rel="alternate" type="text/xml+oembed" href="/oembed?format=xml">
<link rel="alternate" type="application/json+oembed" href="/oembed?format=json">
<link rel="alternate" hreflang="de" href="/de/post/1">
<link rel="stylesheet" href="/s.css">
</head><body><meta property="og:title" content="from body"></body></html>`

func TestPagemetaFull(t *testing.T) {
	p := pagemetaParse(t, pagemetaFull, "https://example.com/post/1?x=1")
	want := &Page{
		URL:         "https://example.com/post/1?x=1",
		Title:       "OG title",
		Description: "OG description",
		SiteName:    "Example Site",
		Canonical:   "https://example.com/post/1",
		Type:        "article",
		TwitterCard: "summary_large_image",
		Images: []Media{
			{URL: "https://example.com/img/a-secure.png", Width: 1200, Height: 630, Alt: "An image"},
			{URL: "https://cdn.example.com/b.jpg", Type: "image/jpeg"},
			{URL: "https://example.com/img/tw.png"},
		},
		Videos: []Media{
			{URL: "https://example.com/v.mp4", Type: "video/mp4"},
			{URL: "https://example.com/embed/1", Type: "text/html", Width: 640},
		},
		OEmbed: []Link{
			{URL: "https://example.com/oembed?format=json", Type: "application/json+oembed"},
			{URL: "https://example.com/oembed?format=xml", Type: "text/xml+oembed"},
		},
		Feeds: []Link{
			{URL: "https://example.com/feed.xml", Type: "application/rss+xml", Title: "RSS"},
			{URL: "https://example.com/atom.xml", Type: "application/atom+xml"},
			{URL: "https://example.com/feed.json", Type: "application/feed+json"},
		},
		Icons: []Icon{
			{URL: "https://example.com/favicon-32.png", Rel: "icon", Type: "image/png", Sizes: []Size{{32, 32}}},
			{URL: "https://example.com/favicon.ico", Rel: "icon"},
			{URL: "https://example.com/icon.svg", Rel: "icon", Type: "image/svg+xml", Scalable: true},
			{URL: "https://example.com/apple.png", Rel: "apple-touch-icon", Sizes: []Size{{180, 180}}},
		},
		Manifest: "https://example.com/site.webmanifest",
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got\n%+v\nwant\n%+v", p, want)
	}
}

func TestPagemetaFallbacks(t *testing.T) {
	p := pagemetaParse(t, `<title>T</title><meta name=description content=" a
  b "><meta name=application-name content=App><meta property=og:url content=/c>`, "http://h.test/x")
	if p.Title != "T" || p.Description != "a b" || p.SiteName != "App" || p.Canonical != "http://h.test/c" {
		t.Errorf("got %+v", p)
	}
	p = pagemetaParse(t, `<title>T</title><meta name=twitter:title content=TT><meta name=twitter:description content=TD><meta name="OG:Title" content=O>`, "")
	if p.Title != "O" || p.Description != "TD" {
		t.Errorf("got %+v", p)
	}
	// The SVG title is not the document title.
	p = pagemetaParse(t, `<svg><title>svg</title></svg>`, "")
	if p.Title != "" {
		t.Errorf("svg title used: %q", p.Title)
	}
}

func TestPagemetaFallbackIcon(t *testing.T) {
	p := pagemetaParse(t, `<link rel=apple-touch-icon href=/a.png>`, "https://h.test:8443/deep/page")
	want := []Icon{
		{URL: "https://h.test:8443/a.png", Rel: "apple-touch-icon"},
		{URL: "https://h.test:8443/favicon.ico", Rel: "fallback", Type: "image/x-icon"},
	}
	if !reflect.DeepEqual(p.Icons, want) {
		t.Errorf("got %+v", p.Icons)
	}
	// No page URL: no fallback; relative URLs kept as written.
	p = pagemetaParse(t, `<link rel=icon href=i.png>`, "")
	if len(p.Icons) != 1 || p.Icons[0].URL != "i.png" {
		t.Errorf("got %+v", p.Icons)
	}
	// The fallback is at the page's origin, not at the <base href> one.
	p = pagemetaParse(t, `<base href="https://cdn.other/x/"><link rel=apple-touch-icon href=a.png>`, "https://h.test/deep/page")
	want = []Icon{
		{URL: "https://cdn.other/x/a.png", Rel: "apple-touch-icon"},
		{URL: "https://h.test/favicon.ico", Rel: "fallback", Type: "image/x-icon"},
	}
	if !reflect.DeepEqual(p.Icons, want) {
		t.Errorf("with <base>: got %+v", p.Icons)
	}
	// rel=icon with an unusable URL still means "this page has icons".
	p = pagemetaParse(t, `<link rel=icon href="javascript:x">`, "https://h.test/")
	if len(p.Icons) != 0 {
		t.Errorf("got %+v", p.Icons)
	}
}

func TestPagemetaBaseAndSchemes(t *testing.T) {
	p := pagemetaParse(t, `<base href="/sub/"><base href="/other/">
<link rel=icon href=i.png><link rel=icon href="data:image/png;base64,AA==">
<link rel=icon href="javascript:alert(1)"><link rel=icon href="file:///etc/passwd">
<meta property=og:image content="ftp://h/x.png">`, "https://h.test/a/b")
	var got []string
	for _, ic := range p.Icons {
		got = append(got, ic.URL)
	}
	want := []string{"https://h.test/sub/i.png", "data:image/png;base64,AA=="}
	if !reflect.DeepEqual(got, want) || len(p.Images) != 0 {
		t.Errorf("icons %v images %v", got, p.Images)
	}
}

func TestPagemetaOGStructured(t *testing.T) {
	// Properties before any og:image, and og:image:url right after
	// og:image, do not create or change images.
	p := pagemetaParse(t, `<meta property=og:image:width content=5>
<meta property=og:image content=https://h/a.png><meta property=og:image:url content=https://h/a.png>
<meta property=og:image:width content=4>
<meta property=og:image:width content=-3><meta property=og:image:height content=abc>
<meta property=og:image:secure_url content=http://h/insecure.png>
<meta property=og:image:url content=https://h/b.png><meta property=og:image:width content=7>
<meta property=og:image content=https://h/a.png><meta property=og:image:width content=9>
<meta property=og:video content=https://h/v.mp4><meta property=og:image:width content=11>
<meta property=og:video:width content=12>`, "")
	want := []Media{{URL: "https://h/a.png", Width: 4}, {URL: "https://h/b.png", Width: 7}}
	if !reflect.DeepEqual(p.Images, want) {
		t.Errorf("got %+v", p.Images)
	}
	// og:image:width after an og:video applies to neither.
	if want := []Media{{URL: "https://h/v.mp4", Width: 12}}; !reflect.DeepEqual(p.Videos, want) {
		t.Errorf("videos %+v, want %+v", p.Videos, want)
	}
}

func TestPagemetaBestIcon(t *testing.T) {
	p := &Page{Icons: []Icon{
		{URL: "fallback", Rel: "fallback"},
		{URL: "nosize", Rel: "icon"},
		{URL: "16", Rel: "icon", Sizes: []Size{{16, 16}}},
		{URL: "48+64", Rel: "icon", Sizes: []Size{{64, 64}, {48, 48}}},
		{URL: "180", Rel: "apple-touch-icon", Sizes: []Size{{180, 180}}},
		{URL: "maskable512", Rel: "manifest", Purpose: "maskable", Sizes: []Size{{32, 32}}},
		{URL: "wide", Rel: "icon", Sizes: []Size{{100, 20}}},
	}}
	for _, tc := range []struct {
		px   int
		want string
	}{{16, "16"}, {32, "48+64"}, {48, "48+64"}, {50, "48+64"}, {100, "wide"}, {150, "180"}, {1000, "180"}, {8, "16"}} {
		ic, ok := p.BestIcon(tc.px)
		if !ok || ic.URL != tc.want {
			t.Errorf("BestIcon(%d) = %q, want %q", tc.px, ic.URL, tc.want)
		}
	}
	p.Icons = append(p.Icons, Icon{URL: "svg", Rel: "icon", Scalable: true})
	if ic, _ := p.BestIcon(32); ic.URL != "svg" {
		t.Errorf("scalable not preferred: %q", ic.URL)
	}
	if ic, _ := p.BestIcon(16); ic.URL != "16" {
		t.Errorf("exact not preferred over scalable: %q", ic.URL)
	}
	p.Icons = p.Icons[:2]
	if ic, _ := p.BestIcon(16); ic.URL != "nosize" {
		t.Errorf("got %q", ic.URL)
	}
	p.Icons = p.Icons[:1]
	if ic, _ := p.BestIcon(16); ic.URL != "fallback" {
		t.Errorf("got %q", ic.URL)
	}
	if _, ok := (&Page{}).BestIcon(16); ok {
		t.Error("ok with no icons")
	}
}

func TestPagemetaParseSizes(t *testing.T) {
	s, any := ParseSizes(" 16x16 32X32 any bad 0x5 x5 123456x1 +5x5 48x48x2 ")
	if !any || !reflect.DeepEqual(s, []Size{{16, 16}, {32, 32}}) {
		t.Errorf("got %v %v", s, any)
	}
}

func TestPagemetaParseManifest(t *testing.T) {
	icons, err := ParseManifest([]byte(`{"name":"x","icons":[
{"src":"icons/192.png","sizes":"192x192","type":"image/png"},
{"src":"/m.png","sizes":"512x512","purpose":"maskable any"},
{"src":"javascript:x"},{"src":""}]}`), pagemetaURL(t, "https://h.test/app/manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Icon{
		{URL: "https://h.test/app/icons/192.png", Rel: "manifest", Type: "image/png", Sizes: []Size{{192, 192}}},
		{URL: "https://h.test/m.png", Rel: "manifest", Sizes: []Size{{512, 512}}, Purpose: "maskable any"},
	}
	if !reflect.DeepEqual(icons, want) {
		t.Errorf("got %+v", icons)
	}
	if _, err := ParseManifest([]byte(`{"icons":`), nil); err == nil {
		t.Error("no error for bad JSON")
	}
}

// pagemetaFailReader fails the test if read: Parse must stop before it.
type pagemetaFailReader struct{ t *testing.T }

func (r pagemetaFailReader) Read([]byte) (int, error) {
	r.t.Error("read past <body")
	return 0, io.EOF
}

func TestPagemetaStopsAtBody(t *testing.T) {
	head := `<title>A</title><meta property=og:title content=B><BODY class=x><meta property=og:description content=late>`
	r := io.MultiReader(strings.NewReader(head), pagemetaFailReader{t})
	p, err := Parse(r, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "B" || p.Description != "" {
		t.Errorf("got %+v", p)
	}
	// One byte at a time, so "<body" straddles reads; "<bodyx" is not
	// a body tag.
	src := `<x-bodyx><bodyx><meta name=description content=d><body>` + strings.Repeat("x", 100) + `<meta name=application-name content=late>`
	p, err = Parse(iotest.OneByteReader(strings.NewReader(src)), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "d" || p.SiteName != "" {
		t.Errorf("got %+v", p)
	}
}

func TestPagemetaMaxBytes(t *testing.T) {
	src := `<meta name=description content=d>` + strings.Repeat(" ", 100) + `<title>late</title>`
	p, err := Parse(strings.NewReader(src), nil, &Options{MaxBytes: 50})
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "d" || p.Title != "" {
		t.Errorf("got %+v", p)
	}
	// Read errors are returned.
	_, err = Parse(iotest.ErrReader(io.ErrUnexpectedEOF), nil, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v", err)
	}
}

func TestPagemetaHostileLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<meta charset=utf-8><title>` + strings.Repeat("é", MaxText) + `</title>`)
	for i := range 1000 {
		b.WriteString(`<link rel=icon sizes="` + strings.Repeat("1x1 ", 100) + `" href=/i` + string(rune('a'+i%26)) + `>`)
		b.WriteString(`<meta property=og:image content=/` + strings.Repeat("x", i) + `>`)
		b.WriteString(`<link rel=alternate type=application/rss+xml href=/f` + strings.Repeat("x", i) + `>`)
	}
	p := pagemetaParse(t, b.String(), "https://h.test/")
	if len(p.Title) > MaxText || !strings.HasPrefix(p.Title, "é") || strings.ContainsRune(p.Title, '\uFFFD') {
		t.Errorf("title length %d", len(p.Title))
	}
	if len(p.Icons) != MaxItems || len(p.Images) != MaxItems || len(p.Feeds) != MaxItems {
		t.Errorf("lists %d %d %d", len(p.Icons), len(p.Images), len(p.Feeds))
	}
	if len(p.Icons[0].Sizes) != MaxItems {
		t.Errorf("sizes %d", len(p.Icons[0].Sizes))
	}
}

func TestPagemetaFetch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dir/page", http.StatusFound)
	})
	mux.HandleFunc("/dir/page", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "pagemeta-test" {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "text/html; charset=windows-1252")
		io.WriteString(w, "<title>caf\xe9</title><link rel=icon href=i.png sizes=16x16><link rel=manifest href=m.json><body>")
	})
	mux.HandleFunc("/dir/m.json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"icons":[{"src":"big.png","sizes":"512x512"}]}`)
	})
	mux.HandleFunc("/feed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		io.WriteString(w, "<rss/>")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx := context.Background()

	opts := &Options{Client: srv.Client(), UserAgent: "pagemeta-test"}
	p, err := Fetch(ctx, srv.URL+"/start", opts)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "café" || p.URL != srv.URL+"/dir/page" || len(p.Icons) != 1 || p.Icons[0].URL != srv.URL+"/dir/i.png" {
		t.Errorf("got %+v", p)
	}
	opts.FollowManifest = true
	p, err = Fetch(ctx, srv.URL+"/start", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Icons) != 2 || p.Icons[1].URL != srv.URL+"/dir/big.png" || p.Icons[1].Rel != "manifest" {
		t.Errorf("icons %+v", p.Icons)
	}
	if ic, _ := p.BestIcon(256); ic.URL != srv.URL+"/dir/big.png" {
		t.Errorf("best %q", ic.URL)
	}

	_, err = Fetch(ctx, srv.URL+"/feed", opts)
	if !errors.Is(err, ErrNotHTML) {
		t.Errorf("feed: err = %v", err)
	}
	_, err = Fetch(ctx, srv.URL+"/missing", opts)
	var se *StatusError
	if !errors.As(err, &se) || se.StatusCode != 404 {
		t.Errorf("missing: err = %v", err)
	}
	if _, err = Fetch(ctx, "file:///etc/passwd", opts); err == nil {
		t.Error("file URL fetched")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = Fetch(cctx, srv.URL+"/dir/page", opts); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}

func TestPagemetaFetchManifestLimits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<link rel=manifest href=/big.json><link rel=manifest href=/second.json>")
	})
	mux.HandleFunc("/big.json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"icons":[{"src":"x.png"}],"pad":"`+strings.Repeat("x", DefaultMaxManifestBytes)+`"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	p, err := Fetch(context.Background(), srv.URL+"/", &Options{Client: srv.Client(), FollowManifest: true})
	if err != nil {
		t.Fatal(err)
	}
	// The oversized manifest is ignored; the page's fallback icon stays.
	if p.Manifest != srv.URL+"/big.json" || len(p.Icons) != 1 || p.Icons[0].Rel != "fallback" {
		t.Errorf("got %+v", p)
	}
}

func FuzzPagemetaParse(f *testing.F) {
	f.Add(pagemetaFull)
	f.Add(`<meta property=og:image:url content=x><link rel="icon alternate" sizes=any href=y type=application/rss+xml>`)
	base, _ := url.Parse("https://h.test/a/")
	f.Fuzz(func(t *testing.T, s string) {
		p, err := Parse(strings.NewReader(s), base, &Options{MaxBytes: 1 << 16})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Icons) > MaxItems || len(p.Images) > MaxItems || len(p.Videos) > MaxItems || len(p.Feeds) > MaxItems || len(p.OEmbed) > MaxItems {
			t.Fatal("list over MaxItems")
		}
		if len(p.Title) > MaxText || len(p.Description) > MaxText {
			t.Fatal("text over MaxText")
		}
		p.BestIcon(32)
	})
}
