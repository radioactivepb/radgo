package pagemeta

import (
	"errors"
	"io"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

func regressParse(t *testing.T, head string) *Page {
	t.Helper()
	u, _ := url.Parse("https://User:pw@Site.example:443/dir/page")
	p, err := Parse(strings.NewReader(head), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mediaURLs(m []Media) (s []string) {
	for _, v := range m {
		s = append(s, v.URL)
	}
	return s
}

// TYPO3 writes og:image:secure_url before its og:image; each one once
// replaced the image before it, which left one image of several.
func TestSecureURLBeforeImage(t *testing.T) {
	var head string
	for _, n := range []string{"a", "b", "c"} {
		head += `<meta property="og:image:secure_url" content="https://e.example/` + n + `.jpg">` +
			`<meta property="og:image" content="http://e.example/` + n + `.jpg">` +
			`<meta property="og:image:width" content="100">`
	}
	p := regressParse(t, head)
	want := []string{"https://e.example/a.jpg", "https://e.example/b.jpg", "https://e.example/c.jpg"}
	if got := mediaURLs(p.Images); !reflect.DeepEqual(got, want) {
		t.Errorf("images %v, want %v", got, want)
	}
}

// og:image:url repeating og:image after the secure_url is no new image.
func TestSecureURLThenImageURL(t *testing.T) {
	p := regressParse(t, `<meta property="og:image" content="http://e.example/a.jpg">
<meta property="og:image:secure_url" content="https://cdn.example/a.jpg">
<meta property="og:image:url" content="http://e.example/a.jpg">`)
	if got := mediaURLs(p.Images); !reflect.DeepEqual(got, []string{"https://cdn.example/a.jpg"}) {
		t.Errorf("images %v", got)
	}
}

// URLs resolve as browsers resolve them (the URL Standard), and the
// first <base href> governs those written before it too.
func TestResolveAsBrowsers(t *testing.T) {
	p := regressParse(t, `<link rel=apple-touch-icon href="a.png">
<link rel=canonical href="HTTPS://WWW.Example.ORG:443">
<meta property="og:image" content="http:/cdn.example/i.jpg">
<meta name="twitter:image" content="\\other.example\t.jpg">
<base href="https://base.example/b/">`)
	if got := p.Icons[0].URL; got != "https://base.example/b/a.png" {
		t.Errorf("icon before <base>: %q", got)
	}
	if p.Canonical != "https://www.example.org/" {
		t.Errorf("canonical %q", p.Canonical)
	}
	want := []string{"http://cdn.example/i.jpg", "https://other.example/t.jpg"}
	if got := mediaURLs(p.Images); !reflect.DeepEqual(got, want) {
		t.Errorf("images %v, want %v", got, want)
	}
	// The implied favicon is at the page's origin, without its user
	// info.
	if got := p.Icons[len(p.Icons)-1].URL; got != "https://site.example/favicon.ico" {
		t.Errorf("favicon %q", got)
	}
}

// "<body" that is not a tag does not end the read.
func TestReadHeadPassesOverText(t *testing.T) {
	for _, before := range []string{
		`<script>document.write("<body class=x>")</script>`,
		`<script type="a>b">var s = "</scripts><body>"</SCRIPT >`,
		`<style>/* <body> */</style>`,
		`<!-- <body> -->`,
		`<!--> <!---> <!-- -- ---!>`,
		`<!DOCTYPE html>`,
		`<meta name=x content="<body>">`,
		`<meta name=x content='a<body b'>`,
		`<title>the <body> tag</title>`,
		`<noscript><body></noscript>`,
		`<bodyx><div data-x="1" =">">`,
		`< body> </ body>`,
	} {
		head := before + `<meta property="og:title" content="found">`
		for _, r := range []io.Reader{strings.NewReader(head + "<BODY >x"), iotest.OneByteReader(strings.NewReader(head + "<body>x"))} {
			b, err := readHead(r, DefaultMaxBytes)
			if err != nil || string(b) != head {
				t.Errorf("readHead(%q) = %q, %v", head, b, err)
			}
		}
	}
	// And after a comment or a script the tag still ends the read.
	for _, head := range []string{"<!--x--!>", "<!-->", "<script></script>", `<a b="c"/>`, "<a b=c>"} {
		b, _ := readHead(strings.NewReader(head+"<body>x"), DefaultMaxBytes)
		if string(b) != head {
			t.Errorf("readHead(%q) = %q", head+"<body>x", b)
		}
	}
}

// A manifest is read as leniently as browsers read it.
func TestParseManifestLenient(t *testing.T) {
	base, _ := url.Parse("https://e.example/m/app.json")
	icons, err := ParseManifest([]byte("\ufeff"+`{"icons":[{"src":"a.png","sizes":48,"purpose":["any"]},
"x",null,{"src":7},{"SRC":"no.png","src":"b.png","Sizes":"1x1"},{"src":"///other.example/c.png"}]}`), base)
	if err != nil {
		t.Fatal(err)
	}
	want := []Icon{
		{URL: "https://e.example/m/a.png", Rel: "manifest"},
		{URL: "https://e.example/m/b.png", Rel: "manifest"},
		{URL: "https://other.example/c.png", Rel: "manifest"},
	}
	if !reflect.DeepEqual(icons, want) {
		t.Errorf("got %+v", icons)
	}
	for _, data := range []string{`{}`, `{"icons":"x"}`, `{"ICONS":[{"src":"a"}]}`} {
		if icons, err := ParseManifest([]byte(data), base); err != nil || len(icons) != 0 {
			t.Errorf("%s: %v %v", data, icons, err)
		}
	}
	for _, data := range []string{`[]`, `x`, `{"icons":[],}`} {
		if _, err := ParseManifest([]byte(data), base); err == nil {
			t.Errorf("%s: no error", data)
		}
	}
}

func TestTwitterValueAttribute(t *testing.T) {
	p := regressParse(t, `<meta name="twitter:card" value="summary"><meta name="twitter:image" value="/i.png">
<meta property="og:title" value="not read">`)
	if p.TwitterCard != "summary" || p.Title != "" || len(p.Images) != 1 {
		t.Errorf("got %+v", p)
	}
}

func TestParseReadErrorNamesPackage(t *testing.T) {
	_, err := Parse(iotest.ErrReader(io.ErrClosedPipe), nil, nil)
	if !errors.Is(err, io.ErrClosedPipe) || !strings.HasPrefix(err.Error(), "pagemeta: ") {
		t.Errorf("%v", err)
	}
}

// A long <base href> and many links once took minutes and hundreds of
// gigabytes of allocations.
func TestLongBaseIsBounded(t *testing.T) {
	base := `<base href="https://e.example/` + strings.Repeat("a/", 50000) + `">`
	for _, tag := range []string{`<link href=x>`, `<link rel=icon href=x>`, `<meta property=og:image content=x>`} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		regressParse(t, base+strings.Repeat(tag, 10000))
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<30 {
			t.Errorf("%s: %d MiB allocated", tag, n>>20)
		}
	}
}
