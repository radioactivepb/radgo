package cldrdata

import (
	_ "embed"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

// icuTxt lists the locales ICU ships and which of them hold listPattern
// (L) and NumberElements (N) in their own bundle (gen.go writes it).
//
//go:embed data/icu.txt
var icuTxt string

// Service names the Intl service a Store resolves locales for. V8 makes a
// locale available to a service only when ICU ships it and, for some
// services, its bundle has that service's resource.
type Service uint8

const (
	// AnyService takes every locale ICU ships: Intl.DateTimeFormat and
	// Intl.RelativeTimeFormat (which V8 gives DateFormat's locales).
	AnyService Service = iota
	// ListPatterns takes the locales with ICU listPattern data:
	// Intl.ListFormat.
	ListPatterns
	// NumberElements takes the locales with ICU NumberElements data:
	// Intl.NumberFormat and Intl.DurationFormat (which V8 gives
	// NumberFormat's locales).
	NumberElements
	numServices
)

// key is the letter icu.txt uses for the service's resource, or 0.
func (svc Service) key() byte {
	switch svc {
	case ListPatterns:
		return 'L'
	case NumberElements:
		return 'N'
	}
	return 0
}

// icuLoc is a line of icu.txt: a locale ICU ships, its subtags and the
// resource letters of its own bundle.
type icuLoc struct {
	name, keys string
	tag        locale.Tag
	parsed     bool
}

var icuSets struct {
	parseOnce sync.Once
	locs      []icuLoc
	keys      map[string]string // name -> resource letters
	once      [numServices]sync.Once
	m         [numServices]map[string]bool
}

// parseICU reads icu.txt once for every service.
func parseICU() {
	icuSets.parseOnce.Do(func() {
		n := strings.Count(icuTxt, "\n")
		icuSets.locs = make([]icuLoc, 0, n)
		icuSets.keys = make(map[string]string, n)
		for line := range strings.SplitSeq(icuTxt, "\n") {
			if line == "" || line[0] == '#' {
				continue
			}
			l, k, _ := strings.Cut(line, "\t")
			t, err := locale.Parse(l)
			icuSets.locs = append(icuSets.locs, icuLoc{name: l, keys: k, tag: t, parsed: err == nil})
			icuSets.keys[l] = k
		}
	})
}

// icuLocales returns the locales V8 makes available to svc, built as
// Intl::BuildLocaleSet does: each ICU locale whose bundle (or, through
// ValidateResource's fallback, its language-script or language bundle)
// holds the service's resource, plus each such locale with its script
// removed (ff-Adlm makes ff available, sr-Latn-ME makes sr-ME). The set
// is shared and must not be changed.
func icuLocales(svc Service) map[string]bool {
	icuSets.once[svc].Do(func() {
		parseICU()
		key := svc.key()
		has := func(name string) bool {
			k, ok := icuSets.keys[name]
			return ok && strings.IndexByte(k, key) >= 0
		}
		// validate is ValidateResource: the bundle, then its
		// language-script, then its language.
		validate := func(l icuLoc) bool {
			if has(l.name) {
				return true
			}
			if !l.parsed {
				return false
			}
			t := l.tag
			if t.Script != "" && t.Region != "" && has(t.Language+"-"+t.Script) {
				return true
			}
			return (t.Script != "" || t.Region != "") && has(t.Language)
		}
		set := make(map[string]bool, len(icuSets.locs))
		for _, l := range icuSets.locs {
			if key != 0 && !validate(l) && (l.name != "nb" || !has("no")) {
				continue
			}
			set[l.name] = true
			if t := l.tag; l.parsed && t.Script != "" {
				short := t.Language
				if t.Region != "" {
					short += "-" + t.Region
				}
				set[short] = true
			}
		}
		icuSets.m[svc] = set
	})
	return icuSets.m[svc]
}
