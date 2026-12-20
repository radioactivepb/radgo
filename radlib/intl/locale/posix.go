package locale

import (
	"os"
	"strings"
)

// posixModifiers maps glibc locale modifiers (the part after "@") to the
// BCP 47 subtags they stand for.
var posixModifiers = map[string]struct{ script, variant string }{
	"latin":      {script: "Latn"},
	"cyrillic":   {script: "Cyrl"},
	"devanagari": {script: "Deva"},
	"arabic":     {script: "Arab"},
	"valencia":   {variant: "valencia"},
}

// FromPOSIX converts a POSIX locale name, as found in LANG and the LC_*
// environment variables ("de_DE.UTF-8", "sr_RS@latin", "ca_ES@valencia"),
// to a Tag. The codeset is dropped, known modifiers become a script or
// variant subtag and others ("@euro") are dropped. "C" and "POSIX" give
// en-US-u-va-posix, as ICU does. The result is canonicalized.
func FromPOSIX(s string) (Tag, error) {
	name, mod, _ := strings.Cut(s, "@")
	name, _, _ = strings.Cut(name, ".")
	if name == "C" || name == "POSIX" {
		return Parse("en-US-u-va-posix")
	}
	t, err := Parse(strings.ReplaceAll(name, "_", "-"))
	if err != nil {
		return Tag{}, err
	}
	if m, ok := posixModifiers[strings.ToLower(mod)]; ok {
		if m.script != "" && t.Script == "" {
			t.Script = m.script
		}
		if m.variant != "" {
			t.Variants = append(t.Variants, m.variant)
		}
	}
	return t.Canonical(), nil
}

// FromEnv returns the locale the environment sets for a POSIX category
// such as "LC_TIME", "LC_NUMERIC" or "LC_MESSAGES": the first of LC_ALL,
// the category's own variable and LANG that is set, as setlocale(3)
// reads them. Unparsable values give en-US, and so does an environment
// with none set.
//
// For LC_MESSAGES the colon-separated LANGUAGE list comes first, as in
// gettext: its first usable entry wins, unless the locale is C or POSIX.
func FromEnv(category string) Tag {
	name := ""
	for _, v := range []string{"LC_ALL", category, "LANG"} {
		if v == "" {
			continue
		}
		if name = os.Getenv(v); name != "" {
			break
		}
	}
	base, _, _ := strings.Cut(name, ".")
	if category == "LC_MESSAGES" && name != "" && base != "C" && base != "POSIX" {
		for _, n := range strings.Split(os.Getenv("LANGUAGE"), ":") {
			if n == "" {
				continue
			}
			if t, err := FromPOSIX(n); err == nil {
				return t
			}
		}
	}
	if name != "" {
		if t, err := FromPOSIX(name); err == nil {
			return t
		}
	}
	t, _ := Parse("en-US")
	return t
}
