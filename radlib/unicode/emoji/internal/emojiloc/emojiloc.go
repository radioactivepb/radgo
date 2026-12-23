// Package emojiloc finds the locale whose emoji data a locale tag uses. The
// emoji package and its annotations subpackage share it, so that both give
// the same locale.
package emojiloc

import "git.radon.win/radon/radgo/radlib/intl/locale"

// Resolve returns the first locale for which has reports true along CLDR's
// parent chain of tag's base name, or "" if there is none or tag is not a
// valid locale tag. A tag without a script whose likely script is not its
// language's usual one starts from its likely form (zh-TW from
// zh-Hant-TW). The root locale "und" is never asked for.
func Resolve(tag string, has func(loc string) bool) string {
	t, err := locale.Parse(tag)
	if err != nil {
		return ""
	}
	t = t.Canonical()
	start := t.BaseName()
	if t.Script == "" {
		m, err1 := t.Maximize()
		lm, err2 := locale.Tag{Language: t.Language}.Maximize()
		if err1 == nil && err2 == nil && m.Script != lm.Script {
			t.Script = m.Script
			if t.Region == "" {
				t.Region = m.Region
			}
			start = t.BaseName()
		}
	}
	for c := start; c != "" && c != "und"; c = locale.Parent(c) {
		if has(c) {
			return c
		}
	}
	return ""
}
