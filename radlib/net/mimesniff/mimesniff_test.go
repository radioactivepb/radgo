package mimesniff

import (
	"encoding/json"
	"os"
	"testing"
)

func TestWPTMIMETypes(t *testing.T) {
	for _, name := range []string{"mime-types.json", "generated-mime-types.json"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range raw {
			var c struct {
				Input  string  `json:"input"`
				Output *string `json:"output"`
			}
			if json.Unmarshal(r, &c) != nil {
				continue
			}
			n++
			m, ok := ParseMIMEType(c.Input)
			switch {
			case c.Output == nil && ok:
				t.Errorf("%s: %+q parsed as %q, want failure", name, c.Input, m)
			case c.Output != nil && !ok:
				t.Errorf("%s: %+q failed, want %q", name, c.Input, *c.Output)
			case c.Output != nil && m.String() != *c.Output:
				t.Errorf("%s: %+q = %+q, want %+q", name, c.Input, m.String(), *c.Output)
			}
		}
		t.Logf("%s: %d cases", name, n)
	}
}

func TestSniff(t *testing.T) {
	cases := []struct {
		data, supplied string
		opt            Options
		want           string
	}{
		{"  <!DOCTYPE html><p>", "", Options{}, "text/html"},
		{"<html>", "", Options{NoSniff: true}, "text/plain"},
		{"\x89PNG\r\n\x1a\n....", "image/gif", Options{}, "image/png"},
		{"GIF89a...", "", Options{}, "image/gif"},
		{"%PDF-1.7", "application/unknown", Options{}, "application/pdf"},
		{"hello\x00world", "text/plain", Options{CheckApacheBug: true}, "application/octet-stream"},
		{"hello world", "text/plain", Options{CheckApacheBug: true}, "text/plain"},
		{"<?xml version='1.0'?><rss version='2.0'>", "text/html", Options{}, "application/rss+xml"},
		{"<!-- x --><feed>", "text/html", Options{}, "application/atom+xml"},
		{"<p>hi", "text/html; charset=utf-8", Options{}, "text/html;charset=utf-8"},
		{"\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp41isom", "", Options{}, "video/mp4"},
		{"\x1a\x45\xdf\xa3\x42\x82\x84webm\x42\x87\x81\x02", "", Options{}, "video/webm"},
		{"PK\x03\x04", "", Options{}, "application/zip"},
		{"\x00\x01\x02", "", Options{}, "application/octet-stream"},
	}
	for _, c := range cases {
		if got := Sniff([]byte(c.data), c.supplied, c.opt); got != c.want {
			t.Errorf("Sniff(%q, %q, %+v) = %q, want %q", c.data, c.supplied, c.opt, got, c.want)
		}
	}
	if SniffFont([]byte("wOF2....")) != "font/woff2" {
		t.Error("SniffFont")
	}
}

func FuzzParse(f *testing.F) {
	f.Add("text/html;charset=\"utf-8\\\"\";x=y")
	f.Fuzz(func(t *testing.T, s string) {
		m, ok := ParseMIMEType(s)
		if !ok {
			return
		}
		out := m.String()
		m2, ok := ParseMIMEType(out)
		if !ok || m2.String() != out {
			t.Fatalf("%q -> %q does not round trip", s, out)
		}
		Sniff([]byte(s), s, Options{})
	})
}

// FuzzSniff runs every sniffer over arbitrary bytes; the media sniffers
// (MP4, WebM, MP3) walk box and frame lengths taken from the input.
func FuzzSniff(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"))
	f.Add([]byte("\x1a\x45\xdf\xa3\x01\x00\x00\x00\x00\x00\x00\x1f\x42\x82\x84webm"))
	f.Add([]byte("\xff\xfb\x90\x64\x00\x00\x00\x00"))
	f.Add([]byte("ID3\x03\x00\x00\x00\x00\x00\x0a"))
	f.Add([]byte("  <!DOCTYPE HTML>"))
	f.Add([]byte("\xef\xbb\xbf<?xml version=\"1.0\"?><rss"))
	f.Fuzz(func(t *testing.T, b []byte) {
		SniffImage(b)
		SniffAudioVideo(b)
		SniffFont(b)
		SniffArchive(b)
		SniffUnknown(b, true)
		SniffTextOrBinary(b)
		for _, supplied := range []string{"", "text/plain", "text/html", "application/rss+xml", "image/png", "audio/mpeg", "unknown/unknown", "text/xml"} {
			Sniff(b, supplied, Options{})
			Sniff(b, supplied, Options{NoSniff: true, CheckApacheBug: true})
		}
	})
}
