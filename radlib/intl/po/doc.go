// Package po reads and writes GNU gettext catalogs: PO files, the text
// format translators and platforms such as Weblate work in, and the
// compiled MO files, and loads them into intl/message catalogs.
//
// ReadPO keeps everything a PO file holds: translator, extracted and
// reference comments, flags (fuzzy, c-format, ...), the previous msgid of
// fuzzy entries, contexts (msgctxt), plural forms and obsolete ("#~")
// entries, so WritePO can write it back. ReadMO and WriteMO read and
// write the binary form (WriteMO leaves out fuzzy and untranslated
// entries and the header's creation date, as msgfmt does). Both readers
// take untrusted input: sizes and
// item counts are bounded by Options, MO table offsets are checked, and
// Plural-Forms expressions by MaxPluralExprLength and a nesting limit.
//
//	f, err := po.ReadPO(r, nil)
//	cat, err := message.NewCatalog("en")
//	err = f.AddTo(cat, "de", nil)
//	s := cat.Printer("de").T("Open", nil)
//
// For intl/message, translations are MessageFormat text: "{name}"
// arguments work in them, and a gettext plural entry becomes a
// {count, plural, ...} message whose cases are the locale's CLDR plural
// categories (intl/plural), each with the msgstr form the file's
// Plural-Forms expression picks for its numbers (see File.Messages). An
// entry with a context is keyed Key(context, msgid), as gettext's
// pgettext does. PluralForms evaluates Plural-Forms directly, for code
// that picks forms itself.
//
// printf-style placeholders are not converted: an entry flagged
// c-format or python-format, as nearly every gettext plural entry is,
// keeps %d as literal text, and a literal # in a plural case becomes
// the count. Convert them to MessageFormat first (%d to # in a plural
// entry). A Plural-Forms rule that needs too many exact cases to match
// gettext, such as Hebrew's four-form rule, fails with
// ErrPluralMismatch unless LoadOptions.ApproximatePlurals is set.
//
// Only UTF-8 files are read (most PO files today); a file whose header
// names another charset is refused with ErrUnsupported. String
// extraction from Go source is not part of this package.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Checked against GNU gettext 0.21 on the 1,801 PO and POT files of the
// gettext, GLib and GTK sources. ReadPO reads every one msgfmt accepts.
// WriteMO gives the bytes of msgfmt --no-hash for the 1,788 without
// system-dependent strings that msgfmt compiles to a file, and glibc's
// gettext finds every message and plural form in the files it writes.
// WritePO rewrites msgcat's layout byte for byte for 1,736 of them; in
// the others a few long lines wrap elsewhere, or a control character is
// escaped that msgcat writes raw. Files that Weblate or other tools
// wrote have not been compared.
package po
