package media

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// chromeUnsupported lists features Chrome 158 does not implement, so it
// treats them as unknown.
var chromeUnsupported = []string{"scan", "video-dynamic-range", "prefers-reduced-transparency",
	"prefers-reduced-data", "environment-blending", "nav-controls", "inverted-colors"}

// knownChromeDiff lists queries where Chrome departs from Media Queries
// 4 and this package follows the specification.
var knownChromeDiff = map[string]string{
	"not (resolution: -300dpi)":  "MQ4 makes negative values valid (and false); Chrome treats them as unknown",
	"(aspect-ratio: 0/0)":        "Chrome serializes the degenerate ratio 0/0 as 1 / 0",
	"(aspect-ratio: calc(16/9))": "math functions in ratios are not supported",
}

// TestChrome compares parsing, serialization and evaluation with
// matchMedia() in headless Chrome (testdata/chrome.sh).
func TestChrome(t *testing.T) {
	f, err := os.Open("testdata/chrome.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Env struct{ W, H, SW, SH, DPR float64 }
		Q   [][3]any
	}
	if err := json.NewDecoder(z).Decode(&data); err != nil {
		t.Fatal(err)
	}
	// Headless Chrome: an 8-bit sRGB screen with no pointer.
	env := &Env{Width: data.Env.W, Height: data.Env.H, DeviceWidth: data.Env.SW,
		DeviceHeight: data.Env.SH, Resolution: data.Env.DPR, Color: 8}
rows:
	for _, r := range data.Q {
		q, text, match := r[0].(string), r[1].(string), r[2].(bool)
		if _, ok := knownChromeDiff[q]; ok {
			continue
		}
		for _, u := range chromeUnsupported {
			if strings.Contains(q, u) {
				continue rows
			}
		}
		l := Parse(q)
		if got := l.String(); got != text {
			t.Errorf("%q serializes as %q, Chrome %q", q, got, text)
		}
		if got := l.Match(env); got != match {
			t.Errorf("%q matches %v, Chrome %v", q, got, match)
		}
		// The serialization parses back to itself.
		if again := Parse(l.String()).String(); again != l.String() {
			t.Errorf("%q: %q reserializes as %q", q, l.String(), again)
		}
	}
}
