package text

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// userLanguages returns the languages of the user, best first, as BCP 47
// tags. They are read once per process. Tests replace it.
var userLanguages = sync.OnceValue(systemLanguages)

// envLanguages reads the user's languages from the environment, as Linux
// and the BSDs set them: those of LANGUAGE, then the locale's. In the C
// locale, or in none, there are none, and gettext ignores LANGUAGE too.
func envLanguages(getenv func(string) string) []string {
	isC := func(name string) bool {
		name, _, _ = strings.Cut(name, "@")
		name, _, _ = strings.Cut(name, ".")
		return name == "" || name == "C" || name == "POSIX"
	}
	loc := cmp.Or(getenv("LC_ALL"), getenv("LC_CTYPE"), getenv("LANG"))
	if isC(loc) {
		return nil
	}
	var out []string
	for _, name := range append(strings.Split(getenv("LANGUAGE"), ":"), loc) {
		if isC(name) {
			continue
		}
		if t, err := locale.FromPOSIX(name); err == nil {
			out = append(out, t.String())
		}
	}
	return out
}

// hanKinds returns how the readers of langs expect Han characters to be
// drawn, best first: "zh-cn", "zh-tw", "zh-hk" (Hong Kong and Macau),
// "ja" and "ko". Languages written without them are skipped.
func hanKinds(langs []string) []string {
	var out []string
	for _, l := range langs {
		t, err := locale.Parse(l)
		if err != nil {
			continue
		}
		if t, err = t.Canonical().Maximize(); err != nil {
			continue
		}
		var kind string
		switch t.Script {
		case "Jpan", "Hira", "Kana", "Hrkt":
			kind = "ja"
		case "Kore", "Hang":
			kind = "ko"
		case "Hans":
			kind = "zh-cn"
		case "Hant":
			kind = "zh-tw"
			if t.Region == "HK" || t.Region == "MO" {
				kind = "zh-hk"
			}
		default:
			if t.Language == "zh" {
				kind = "zh-cn"
			}
		}
		if kind != "" && !slices.Contains(out, kind) {
			out = append(out, kind)
		}
	}
	return out
}
