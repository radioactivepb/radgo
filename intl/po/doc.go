// Package po reads and writes GNU gettext catalogs: PO files, the text
// format translators and platforms such as Weblate work in, and the
// compiled MO files, and loads them into intl/message catalogs.
//
// ReadPO keeps everything a PO file holds: translator, extracted and
// reference comments, flags (fuzzy, c-format, ...), the previous msgid of
// fuzzy entries, contexts (msgctxt), plural forms and obsolete ("#~")
// entries, so WritePO can write it back. ReadMO and WriteMO read and
// write the binary form (WriteMO leaves out fuzzy and untranslated
// entries, as msgfmt does). Both readers take untrusted input: sizes and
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
// Experimental: MO files written here were read back with Python's
// gettext module, MO files from an independent packer
// (testdata/mkmo.py, with and without a hash table, both byte orders)
// are read, and Plural-Forms evaluation matches Python's gettext.c2py
// on 19 expressions (testdata/ref.py: the rules in the gettext manual
// and a few unusual ones) for 308 counts. Files have not been checked
// against GNU msgfmt, msgmerge or Weblate output yet.
package po
