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
// and the BSDs set them: those of LANGUAGE, then the locale's for messages
// and for characters. In the C locale there are none, and gettext ignores
// LANGUAGE too.
func envLanguages(getenv func(string) string) []string {
	isC := func(name string) bool {
		name, _, _ = strings.Cut(name, "@")
		name, _, _ = strings.Cut(name, ".")
		return name == "" || name == "C" || name == "POSIX"
	}
	messages := cmp.Or(getenv("LC_ALL"), getenv("LC_MESSAGES"), getenv("LANG"))
	names := []string{messages, cmp.Or(getenv("LC_ALL"), getenv("LC_CTYPE"), getenv("LANG"))}
	if !isC(messages) {
		names = append(strings.Split(getenv("LANGUAGE"), ":"), names...)
	}
	var out []string
	for _, name := range names {
		if isC(name) {
			continue
		}
		if t, err := locale.FromPOSIX(name); err == nil && !slices.Contains(out, t.String()) {
			out = append(out, t.String())
		}
	}
	return out
}

// chosenLanguages returns the languages of a Mac's list that the user can
// be taken to read. Some Macs list every language macOS has, Chinese and
// Japanese among them, behind the one chosen; of such a list only the
// first counts.
func chosenLanguages(list []string) []string {
	const most = 12 // more than anyone adds by hand
	if len(list) > most {
		return list[:1]
	}
	return list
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

// readsMacau reports whether the first of langs that hanKinds takes for
// "zh-hk" is Macau's.
func readsMacau(langs []string) bool {
	for _, l := range langs {
		if !slices.Equal(hanKinds([]string{l}), []string{"zh-hk"}) {
			continue
		}
		t, err := locale.Parse(l)
		if err != nil {
			return false
		}
		t, err = t.Canonical().Maximize()
		return err == nil && t.Region == "MO"
	}
	return false
}
