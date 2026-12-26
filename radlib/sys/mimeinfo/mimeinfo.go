package mimeinfo

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

const (
	// DefaultMaxFileSize is the largest database file Open reads, in
	// bytes. Larger files are skipped with an error wrapping ErrTooLarge.
	DefaultMaxFileSize = 8 << 20

	// DefaultMaxHeadSize is the most bytes of a file TypeOfFile reads
	// for the content rules, and the most MagicSize returns.
	DefaultMaxHeadSize = 64 << 10

	// checkInterval is how long the package-level functions trust the
	// database they read before checking whether its folders changed.
	checkInterval = 5 * time.Second
)

// Fixed limits on the database files (see the package documentation).
const (
	maxXMLSize     = 1 << 20 // bytes of one type's XML file
	maxGlobs       = 1 << 16 // glob lines per folder
	maxSections    = 1 << 14 // magic sections per folder
	maxMatchlets   = 1 << 18 // magic rules per folder
	maxIndent      = 32      // magic nesting
	maxMagicOffset = 1 << 24 // start offset and range of a magic rule
	maxPairs       = 1 << 16 // lines of aliases, subclasses, icons per folder
	maxNameLen     = 1024    // bytes of a file name matched against globs
	maxDepth       = 32      // subclass levels IsA follows
	magicBudget    = 1 << 24 // byte comparisons per content check
	textSniffSize  = 512     // bytes TypeOfFile reads when no rule needs more
	maxCommentSets = 4096    // types whose comments a DB keeps
)

var (
	// ErrTooLarge reports a database file over its size or count limit.
	ErrTooLarge = errors.New("mimeinfo: database file too large")
	// ErrFormat reports a database file whose structure is broken. The
	// parts before the damage are used.
	ErrFormat = errors.New("mimeinfo: malformed database file")
)

// Types this package returns on its own.
const (
	octetStream  = "application/octet-stream"
	textPlain    = "text/plain"
	zeroSize     = "application/x-zerosize"
	desktopEntry = "application/x-desktop"
)

// SearchPath returns the shared-mime-info folders in priority order:
// "mime" under the user's data folder (sys/dirs DataHome, on Linux
// $XDG_DATA_HOME or ~/.local/share) and then under each system data
// folder (DataDirs, on Linux $XDG_DATA_DIRS or /usr/local/share and
// /usr/share).
func SearchPath() []string {
	d := dirs.Default()
	var out []string
	if h := d.DataHome(); h != "" {
		out = append(out, filepath.Join(h, "mime"))
	}
	for _, x := range d.DataDirs() {
		out = append(out, filepath.Join(x, "mime"))
	}
	return out
}

// backend answers the questions; *DB and the Windows and macOS system
// lookups implement it.
type backend interface {
	TypeOf(name string, head []byte) string
	Comment(mime, lang string) string
	IconNames(mime string) []string
	IsA(mime, parent string) bool
	MagicSize() int
}

// TypeOf returns the type of a file called name whose first bytes are
// head, from the system's database (see the package documentation).
// name may be a path; only its last element is used, and "" skips the
// name. head may be nil when the content is not at hand; pass at least
// MagicSize bytes, or the whole file if it is shorter, for the best
// answer. TypeOf reads no file and never fails: with nothing to go on it
// returns "application/octet-stream".
func TypeOf(name string, head []byte) string {
	return system().TypeOf(name, head)
}

// TypeOfFile returns the type of the file at path, from the system's
// database. It follows symbolic links, returns an inode/ type
// ("inode/directory", "inode/chardevice", "inode/blockdevice",
// "inode/fifo", "inode/socket", and "inode/symlink" for a link whose
// target is missing or loops) for what is not a regular file, and
// otherwise reads up to MagicSize bytes and calls TypeOf. An empty file
// is "application/x-zerosize", whatever its name, as in GIO. The error is from
// os.Stat, os.Open or the read.
func TypeOfFile(path string) (string, error) {
	return typeOfFile(system(), path)
}

// Comment returns the system's description of the type, such as
// "PNG image", in language lang: a BCP 47 tag or POSIX locale name like
// "pt-BR", "pt_BR.UTF-8" or "sr@latin", which falls back to the bare
// language ("pt") and then to the untranslated (English) text. An empty
// lang asks for the untranslated text. It returns "" when the type has
// no description. On Windows and macOS lang is ignored and the text is
// in the language the system chooses.
func Comment(mime, lang string) string { return system().Comment(mime, lang) }

// IconNames returns icon names for the type, best first, for
// sys/icontheme's Theme.FindAny: the type's own icon when the database
// names one, the type with "/" replaced by "-" ("text-x-go"), and the
// generic icon ("text-x-script", or the media type's
// "<media>-x-generic"). It returns nil for a string that is not a type.
func IconNames(mime string) []string { return system().IconNames(mime) }

// IsA reports whether the type is parent or a kind of it, following
// aliases and the subclass tree: "application/x-shellscript" is a
// "text/plain", every text/ type is a "text/plain", every type outside
// inode/ is an "application/octet-stream", and parent "image/*" matches
// every image/ type. On Windows only the general rules are known, not which
// application/ types are text: application/json is not a "text/plain" there.
// This may get better.
func IsA(mime, parent string) bool { return system().IsA(mime, parent) }

// MagicSize returns how many bytes of a file the system's content rules
// look at, at most DefaultMaxHeadSize: the head TypeOf wants.
func MagicSize() int { return system().MagicSize() }

func typeOfFile(b backend, path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		// A link that leads nowhere (or in a circle) is still there to
		// be listed; GIO calls it inode/symlink.
		if li, lerr := os.Lstat(path); lerr == nil && li.Mode()&fs.ModeSymlink != 0 {
			return "inode/symlink", nil
		}
		return "", fmt.Errorf("mimeinfo: %w", err)
	}
	switch m := fi.Mode(); {
	case m.IsDir():
		return "inode/directory", nil
	case m&fs.ModeCharDevice != 0:
		return "inode/chardevice", nil
	case m&fs.ModeDevice != 0:
		return "inode/blockdevice", nil
	case m&fs.ModeNamedPipe != 0:
		return "inode/fifo", nil
	case m&fs.ModeSocket != 0:
		return "inode/socket", nil
	}
	if fi.Size() == 0 {
		// As GIO does: an empty file is not read, so files that only
		// look empty (as in /proc) are not sniffed.
		return zeroSize, nil
	}
	n := max(b.MagicSize(), textSniffSize)
	n = min(n, DefaultMaxHeadSize)
	if fi.Size() < int64(n) {
		n = int(fi.Size())
	}
	head := make([]byte, n)
	if n > 0 {
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("mimeinfo: %w", err)
		}
		k, err := io.ReadFull(f, head)
		f.Close()
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			return "", fmt.Errorf("mimeinfo: %w", err)
		}
		head = head[:k]
	}
	return b.TypeOf(path, head), nil
}

// textSniffLead is how many leading bytes xdgmime's own text check looks
// at.
const textSniffLead = 128

// textual reports whether content no magic rule matched is text/plain, as
// GIO decides it: xdgmime calls it text when its first 128 bytes have no
// control characters other than tab, newline and carriage return,
// whatever comes later (a script with terminal escape sequences further
// on is text), and otherwise GIO's looks_like_text looks at all of it.
func textual(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b[:min(len(b), textSniffLead)] {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
			return looksText(b)
		}
	}
	return true
}

// fallback is the type for content no rule matched.
func fallback(head []byte) string {
	if textual(head) {
		return textPlain
	}
	return octetStream
}

// looksText reports whether all of b reads as text the way GIO's
// looks_like_text does: not empty, and no ASCII control characters (below
// 0x20) other than backspace and GLib's white space (tab, newline, form
// feed, carriage return; not vertical tab). DEL (0x7f) and bytes of 0x80
// and above count as text,
// so text in a legacy encoding (Latin-1, Shift-JIS) or UTF-8 with a stray
// byte is text/plain, as in GIO (#551, #572).
func looksText(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c < 0x20 && c != '\b' && c != '\t' && c != '\n' && c != '\f' && c != '\r' {
			return false
		}
	}
	return true
}

// baseName returns the last element of a path, cut to its last
// maxNameLen bytes.
func baseName(name string) string {
	seps := "/"
	if filepath.Separator != '/' {
		seps = `/\`
	}
	if i := strings.LastIndexAny(name, seps); i >= 0 {
		name = name[i+1:]
	}
	if len(name) > maxNameLen {
		name = name[len(name)-maxNameLen:]
	}
	return name
}

// clean returns a type without parameters and trimmed, in the case it
// was written, or "" if it is not of the form media/subtype. Types are
// compared in lower case (media types are case-insensitive, RFC 6838)
// but returned as the database spells them.
func clean(mime string) string {
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	mime = strings.TrimSpace(mime)
	if !validType(mime) {
		return ""
	}
	return mime
}

// validType reports whether s is media/subtype made of the characters
// RFC 6838 allows in names (plus "*" as a whole subtype), so it is
// safe as a file name part and a registry key.
func validType(s string) bool {
	media, sub, ok := strings.Cut(s, "/")
	if !ok || !validToken(media) || (sub != "*" && !validToken(sub)) {
		return false
	}
	return media != "." && media != ".." && sub != "." && sub != ".."
}

func validToken(s string) bool {
	if s == "" || len(s) > 127 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$&-^_.+", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// genericIsA applies the rules that hold without a subclass tree. m
// and p are cleaned types in any case.
func genericIsA(m, p string) bool {
	m, p = strings.ToLower(m), strings.ToLower(p)
	if m == p {
		return true
	}
	media, _, _ := strings.Cut(m, "/")
	if pm, ok := strings.CutSuffix(p, "/*"); ok && pm == media {
		return true
	}
	if p == textPlain && media == "text" {
		return true
	}
	return p == octetStream && media != "inode"
}

// derivedIcons returns the icon names a type has when the database
// names none: the type with a dash, then the media's generic icon.
func derivedIcons(m string) []string {
	media, _, _ := strings.Cut(m, "/")
	return []string{strings.ReplaceAll(m, "/", "-"), media + "-x-generic"}
}
