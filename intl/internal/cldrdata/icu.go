package cldrdata

import (
	_ "embed"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/intl/locale"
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

var icuSets struct {
	once [numServices]sync.Once
	m    [numServices]map[string]bool
}

// icuLocales returns the locales V8 makes available to svc, built as
// Intl::BuildLocaleSet does: each ICU locale whose bundle (or, through
// ValidateResource's fallback, its language-script or language bundle)
// holds the service's resource, plus each such locale with its script
// removed (ff-Adlm makes ff available, sr-Latn-ME makes sr-ME). The set
// is shared and must not be changed.
func icuLocales(svc Service) map[string]bool {
	icuSets.once[svc].Do(func() {
		keys := map[string]string{}
		var locs []string
		for _, line := range strings.Split(icuTxt, "\n") {
			if line == "" || line[0] == '#' {
				continue
			}
			l, k, _ := strings.Cut(line, "\t")
			keys[l] = k
			locs = append(locs, l)
		}
		var validate func(l string) bool
		validate = func(l string) bool {
			if k, ok := keys[l]; ok && strings.IndexByte(k, svc.key()) >= 0 {
				return true
			}
			t, err := locale.Parse(l)
			if err != nil {
				return false
			}
			switch {
			case t.Script != "" && t.Region != "":
				return validate(t.Language + "-" + t.Script)
			case t.Script != "" || t.Region != "":
				return validate(t.Language)
			}
			return false
		}
		set := make(map[string]bool, len(locs))
		for _, l := range locs {
			if svc.key() != 0 && !validate(l) && (l != "nb" || !validate("no")) {
				continue
			}
			set[l] = true
			if t, err := locale.Parse(l); err == nil && t.Script != "" {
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
