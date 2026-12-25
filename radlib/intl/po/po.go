package po

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Default limits, used when the matching Options field is zero.
const (
	// DefaultMaxSize is the largest PO or MO input read, in bytes, and
	// for MO also the most string bytes its tables may point at in all.
	DefaultMaxSize = 32 << 20
	// DefaultMaxItems is the most items a file may hold: entries,
	// comment lines, references, flags and msgstr forms together.
	DefaultMaxItems = 1 << 20
)

// Errors.
var (
	// ErrTooLarge is returned, wrapped, when input goes over a limit of
	// Options.
	ErrTooLarge = errors.New("po: input too large")
	// ErrFormat is returned, wrapped, for an MO file that is not well
	// formed. PO syntax errors are *SyntaxError.
	ErrFormat = errors.New("po: malformed mo file")
	// ErrPluralForms is returned, wrapped, for an invalid Plural-Forms
	// header.
	ErrPluralForms = errors.New("po: invalid plural forms")
	// ErrPluralMismatch is returned, wrapped, by Messages and AddTo when
	// the file's Plural-Forms cannot be written with the locale's CLDR
	// plural categories (see Messages).
	ErrPluralMismatch = errors.New("po: plural forms do not fit the locale's plural rules")
	// ErrUnsupported is returned, wrapped, for a file in a charset other
	// than UTF-8 (or its subset ASCII), and by WriteMO for a message that
	// needs an MO system-dependent string. It matches
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("po: unsupported")
	// ErrDuplicate is returned, wrapped, by WriteMO when two entries have
	// the same context and msgid.
	ErrDuplicate = errors.New("po: duplicate message")
)

// SyntaxError is a PO syntax error.
type SyntaxError struct {
	Line int // 1-based line number
	Msg  string
}

// Error returns "po: line N: " and Msg.
func (e *SyntaxError) Error() string { return fmt.Sprintf("po: line %d: %s", e.Line, e.Msg) }

// Options bound what ReadPO and ReadMO accept. A nil *Options means all
// defaults.
type Options struct {
	// MaxSize is the largest input, in bytes. Zero or negative means
	// DefaultMaxSize.
	MaxSize int64
	// MaxItems is the most entries, comment lines, references, flags and
	// msgstr forms together. Zero or negative means DefaultMaxItems.
	MaxItems int
}

func (o *Options) limits() (size int64, items int) {
	size, items = DefaultMaxSize, DefaultMaxItems
	if o != nil {
		if o.MaxSize > 0 {
			size = o.MaxSize
		}
		if o.MaxItems > 0 {
			items = o.MaxItems
		}
	}
	return size, items
}

// File is a message catalog: a PO file, or what an MO file holds (no
// comments, flags or untranslated entries).
type File struct {
	// Header is the entry with an empty msgid and no context: its Str[0]
	// holds "Name: value" lines such as "Content-Type: text/plain;
	// charset=UTF-8" and "Plural-Forms: ...". Its comments are the
	// file's leading comments. A zero Header is not written.
	Header Entry
	// Entries are the messages in file order.
	Entries []*Entry
}

// Entry is one message.
type Entry struct {
	// Comments are the translator comments ("# ..."), one per line,
	// without the "# ".
	Comments []string
	// ExtractedComments are comments for translators from the source
	// ("#. ..."), one per line.
	ExtractedComments []string
	// References are source locations ("#: main.go:12"), one per item.
	References []string
	// Flags are the "#," flags, such as "fuzzy" and "c-format".
	Flags []string

	// PrevContext, PrevID and PrevIDPlural are the previous msgctxt,
	// msgid and msgid_plural ("#| msgid ...") msgmerge keeps for fuzzy
	// entries.
	PrevContext, PrevID, PrevIDPlural string

	// Context is msgctxt; empty means none (an empty msgctxt is read as
	// none).
	Context string
	// ID is msgid, the source text.
	ID string
	// IDPlural is msgid_plural; empty for an entry without plural forms.
	IDPlural string
	// Str holds the translation: msgstr as Str[0], or msgstr[0],
	// msgstr[1], ... for an entry with IDPlural. An empty string is
	// untranslated.
	Str []string

	// Obsolete marks an entry kept in "#~" lines, no longer in the
	// source. Obsolete entries are not loaded or written to MO files.
	Obsolete bool
}

// Fuzzy reports whether the entry has the "fuzzy" flag (its translation
// needs review). Fuzzy entries are left out of MO files and catalogs by
// default, as msgfmt does.
func (e *Entry) Fuzzy() bool {
	for _, f := range e.Flags {
		if f == "fuzzy" {
			return true
		}
	}
	return false
}

// Translated reports whether the entry has a translation: Str is not
// empty and no form in it is empty.
func (e *Entry) Translated() bool {
	if len(e.Str) == 0 {
		return false
	}
	for _, s := range e.Str {
		if s == "" {
			return false
		}
	}
	return true
}

// Key returns the key an entry is stored under in an MO file and in a
// message.Catalog loaded by AddTo: id, or context + "\x04" + id when
// context is not empty (gettext's pgettext convention).
func Key(context, id string) string {
	if context == "" {
		return id
	}
	return context + "\x04" + id
}

// HeaderField returns the value of a header field such as "Plural-Forms"
// or "Language" (the name matched without regard to case), or "" when the
// header has none.
func (f *File) HeaderField(name string) string {
	if len(f.Header.Str) == 0 {
		return ""
	}
	for _, line := range strings.Split(f.Header.Str[0], "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// PluralForms parses the header's Plural-Forms field. A file without one,
// or whose field names neither nplurals nor plural (such as "2"), gets
// gettext's default, "nplurals=2; plural=(n != 1);".
func (f *File) PluralForms() (*PluralForms, error) {
	s := f.HeaderField("Plural-Forms")
	if !strings.Contains(s, "nplurals=") && !strings.Contains(s, "plural=") {
		s = germanic
	}
	return ParsePluralForms(s)
}

// checkCharset refuses a header whose Content-Type names a charset other
// than UTF-8 or ASCII ("CHARSET", the template placeholder, is taken as
// UTF-8).
func (f *File) checkCharset() error {
	ct := f.HeaderField("Content-Type")
	_, cs, ok := strings.Cut(strings.ToLower(ct), "charset=")
	if !ok {
		return nil
	}
	cs, _, _ = strings.Cut(cs, ";")
	switch strings.TrimSpace(cs) {
	case "", "utf-8", "utf8", "charset", "ascii", "us-ascii":
		return nil
	}
	return fmt.Errorf("%w charset %q", ErrUnsupported, strings.TrimSpace(cs))
}
