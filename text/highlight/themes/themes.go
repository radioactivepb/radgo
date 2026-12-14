// Package themes bundles color themes for text/highlight: VS Code's
// Dark+ and Light+ (its default themes), GitHub Dark and Light, and
// Solarized Dark and Light. All are MIT licensed; data/SOURCES.md names
// each upstream file and data/LICENSE.* hold the licenses.
//
//	th := themes.ForMode(dark) // Dark+ or Light+
//	th, err := themes.Get("github-light")
//
// Each call parses the theme afresh, so the result is yours to change.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package themes

import (
	"bytes"
	"compress/gzip"
	"embed"
	"errors"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
)

//go:embed data/*.json.gz
var data embed.FS

// Info describes a bundled theme.
type Info struct {
	Name  string // identifier: "dark-plus"
	Title string // display name: "Dark+"
	Dark  bool   // a dark theme
}

var list = []Info{
	{"dark-plus", "Dark+", true},
	{"light-plus", "Light+", false},
	{"github-dark", "GitHub Dark", true},
	{"github-light", "GitHub Light", false},
	{"solarized-dark", "Solarized Dark", true},
	{"solarized-light", "Solarized Light", false},
}

// ErrUnknown is returned by Get for a name that is not a bundled theme.
var ErrUnknown = errors.New("themes: unknown theme")

// List returns the bundled themes.
func List() []Info {
	out := make([]Info, len(list))
	copy(out, list)
	return out
}

func find(name string) (Info, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, t := range list {
		if t.Name == n || strings.ToLower(t.Title) == n {
			return t, true
		}
	}
	return Info{}, false
}

// Source returns a bundled theme's JSON (VS Code color theme format), to
// derive a theme of your own from.
func Source(name string) ([]byte, error) {
	t, ok := find(name)
	if !ok {
		return nil, ErrUnknown
	}
	z, err := data.ReadFile("data/" + t.Name + ".json.gz")
	if err != nil {
		return nil, err
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// Get parses the bundled theme with the given name or title, ignoring
// case ("dark-plus", "Light+").
func Get(name string) (*highlight.Theme, error) {
	src, err := Source(name)
	if err != nil {
		return nil, err
	}
	return highlight.ParseTheme(src)
}

func must(name string) *highlight.Theme {
	th, err := Get(name)
	if err != nil {
		panic("themes: bundled data: " + err.Error())
	}
	return th
}

// DarkPlus returns VS Code's default dark theme.
func DarkPlus() *highlight.Theme { return must("dark-plus") }

// LightPlus returns VS Code's default light theme.
func LightPlus() *highlight.Theme { return must("light-plus") }

// ForMode returns Dark+ for dark mode and Light+ otherwise, to follow the
// system's appearance.
func ForMode(dark bool) *highlight.Theme {
	if dark {
		return DarkPlus()
	}
	return LightPlus()
}
