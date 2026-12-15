// Package message formats ICU MessageFormat (version 1) patterns and keeps
// catalogs of translated messages.
//
// A pattern is text with arguments in braces: {name}, {count, number},
// {when, date, short}, and the selecting forms plural, selectordinal and
// select, which pick one of several nested messages:
//
//	{n, plural, =0 {no files} one {# file} other {# files}}
//
// Plural categories come from intl/plural, and numbers and dates are
// formatted by intl/number and intl/datetime, so the output follows the
// formatter's locale. Apostrophes quote syntax characters as in ICU's
// default (DOUBLE_OPTIONAL) mode. Each part falls back as its package
// does: a locale without CLDR plural rules ("zz", "agq") selects plural
// forms by en's rules (see intl/plural).
//
// A date or time argument is formatted in its own time zone: time.Local
// as the local zone, an IANA Location by its name, and any other Location
// (a time.FixedZone, or what time.Parse makes for "-07:00") at the time's
// UTC offset, to the minute.
//
// A Formatter formats patterns for one locale:
//
//	f, err := message.New("en", message.Options{})
//	s, err := f.Format("{n, plural, one {# file} other {# files}}", message.Args{"n": 3})
//	// s == "3 files"
//
// Parse checks a pattern once and returns a Message to format many times
// with FormatMessage (Format parses its pattern on every call). A missing
// argument or one of the wrong kind is a *FormatError; Options.Lenient
// leaves the placeholder in the output instead. A number or date style or
// skeleton the package does not support is a *FormatError wrapping
// ErrUnsupported.
//
// Formatter, Catalog and Printer are safe for concurrent use; a Catalog
// may gain messages while Printers format from it.
//
// A Catalog holds the messages of an application by locale and key (added
// from maps, JSON or a file system), and a Printer formats a key for a
// user's preferred locales, falling back along the locale's parent chain
// to the catalog's default locale.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package message
