// Package icuhook lets intl packages that follow ICU's own lookups reach
// behaviour that the public APIs of intl/plural and intl/list give in
// Intl's way instead.
//
// The public APIs resolve a locale as Intl does (V8): a locale without
// CLDR plural rules gets en's rules from intl/plural (Intl.PluralRules
// gives en-US), and one without ICU list patterns gets en-US patterns from
// intl/list (Intl.ListFormat gives en-US). Inside Intl.NumberFormat,
// Intl.RelativeTimeFormat and Intl.DurationFormat, ICU uses the locale it
// was given and falls back through its own data to root instead (issues
// #104 and #107): yrl's relative times pick root's "other" plural form,
// bo's durations join with root's list patterns, and lag's dates and
// relative times keep a -u-nu- keyword though Intl.NumberFormat gives
// en-US for lag.
//
// The packages that own the data set these hooks when they are
// initialized, which happens before any package importing them runs.
package icuhook

// HasPluralRules reports whether CLDR has cardinal plural rules for
// locale, a prefix of it or its canonical form (und does not count). Set
// by intl/plural.
var HasPluralRules func(locale string) bool

// Part is a list part as intl/list's Part.
type Part struct{ Type, Value string }

// NewList returns a function that formats a list for tag as ICU's
// ListFormatter does for that locale, with intl/list's types and styles
// ("unit", "narrow"): unlike list.New it does not fall back to en-US for
// a locale whose ICU data has no list patterns. Set by intl/list.
var NewList func(tag, typ, style string) (func(elems []string) []Part, error)

// NewNumber returns a *number.Formatter for tag and opts (a
// number.Options) as ICU's NumberFormat does for that locale: unlike
// number.New it does not fall back to en-US for a locale ICU ships
// without NumberElements (lag, lkt, mgo, za), which then formats with
// root's number data and keeps the tag's -u- keywords. Intl.DateTimeFormat
// and Intl.RelativeTimeFormat format their digits this way. Set by
// intl/number.
var NewNumber func(tag string, opts any) (any, error)
