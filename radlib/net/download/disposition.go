package download

import (
	"mime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxDispositionLength is the longest Content-Disposition value
// ParseDisposition reads, in bytes; a longer value gives no result.
const MaxDispositionLength = 16 << 10

// maxNameBytes is the longest name SafeName returns, in UTF-8 bytes: the
// limit of most file systems.
const maxNameBytes = 255

// maxToDirBytes is the longest name ToDir gives a file, so that the name
// with MetaSuffix, the longest file kept next to it, is still at most
// maxNameBytes.
const maxToDirBytes = maxNameBytes - len(MetaSuffix)

// ParseDisposition parses a Content-Disposition header value (RFC 6266)
// and returns its type in lower case ("attachment", "inline") and its file
// name. The RFC 8187 form filename*=UTF-8”... (or ISO-8859-1) is
// preferred over filename=; a plain filename is also decoded when it is an
// RFC 2047 encoded word or not valid UTF-8 (then read as ISO-8859-1), as
// browsers do. Both are "" when absent.
//
// The parser is lenient, like browsers and unlike mime.ParseMediaType:
// unquoted spaces, duplicate or unknown parameters and a missing type do
// not lose the file name. The name is not safe to use as a path: pass it
// through SafeName. Values longer than MaxDispositionLength give
// "", "".
func ParseDisposition(v string) (typ, filename string) {
	if len(v) > MaxDispositionLength {
		return "", ""
	}
	head, rest, _ := strings.Cut(v, ";")
	typ = strings.ToLower(strings.TrimSpace(head))
	if strings.ContainsRune(typ, '=') {
		// No type, only parameters.
		typ, rest = "", v
	}
	var plain, ext string
	havePlain, haveExt := false, false
	for rest != "" {
		var name, val string
		name, val, rest = nextParam(rest)
		switch name {
		case "filename":
			if !havePlain {
				plain, havePlain = val, true
			}
		case "filename*":
			if !haveExt {
				if s, ok := decodeExtValue(val); ok {
					ext, haveExt = s, true
				}
			}
		}
	}
	if haveExt && ext != "" {
		return typ, ext
	}
	return typ, decodePlain(plain)
}

// nextParam reads one "name=value" parameter from s, which starts after a
// ';', and returns the name in lower case, the value (unquoted) and what
// follows the next ';'.
func nextParam(s string) (name, val, rest string) {
	i := strings.IndexAny(s, "=;")
	if i < 0 {
		return strings.ToLower(strings.TrimSpace(s)), "", ""
	}
	if s[i] == ';' {
		return strings.ToLower(strings.TrimSpace(s[:i])), "", s[i+1:]
	}
	name = strings.ToLower(strings.TrimSpace(s[:i]))
	s = strings.TrimLeft(s[i+1:], " \t")
	if strings.HasPrefix(s, `"`) {
		var b strings.Builder
		j := 1
		for ; j < len(s); j++ {
			c := s[j]
			if c == '\\' && j+1 < len(s) {
				j++
				b.WriteByte(s[j])
				continue
			}
			if c == '"' {
				break
			}
			b.WriteByte(c)
		}
		rest = s[min(j+1, len(s)):]
		if k := strings.IndexByte(rest, ';'); k >= 0 {
			rest = rest[k+1:]
		} else {
			rest = ""
		}
		return name, b.String(), rest
	}
	if k := strings.IndexByte(s, ';'); k >= 0 {
		return name, strings.TrimSpace(s[:k]), s[k+1:]
	}
	return name, strings.TrimSpace(s), ""
}

// decodeExtValue decodes an RFC 8187 ext-value: charset'language'pct-encoded.
func decodeExtValue(v string) (string, bool) {
	charset, rest, ok := strings.Cut(v, "'")
	if !ok {
		return "", false
	}
	_, enc, ok := strings.Cut(rest, "'")
	if !ok {
		return "", false
	}
	raw, ok := percentDecode(enc)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "utf-8":
		if !utf8.ValidString(raw) {
			return "", false
		}
		return raw, true
	case "iso-8859-1":
		return latin1(raw), true
	}
	return "", false
}

func percentDecode(s string) (string, bool) {
	if !strings.Contains(s, "%") {
		return s, true
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '%' {
			b = append(b, c)
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		h, ok1 := unhex(s[i+1])
		l, ok2 := unhex(s[i+2])
		if !ok1 || !ok2 {
			return "", false
		}
		b = append(b, h<<4|l)
		i += 2
	}
	return string(b), true
}

func unhex(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// latin1 reads the bytes of s as ISO-8859-1.
func latin1(s string) string {
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return string(r)
}

// decodePlain decodes a filename= value the way browsers do: RFC 2047
// encoded words, and ISO-8859-1 when it is not valid UTF-8.
func decodePlain(s string) string {
	if strings.Contains(s, "=?") {
		if d, err := new(mime.WordDecoder).DecodeHeader(s); err == nil {
			s = d
		}
	}
	if !utf8.ValidString(s) {
		s = latin1(s)
	}
	return s
}

// SafeName turns a name from a server (a Content-Disposition filename or
// a URL path segment) into a file name that is safe to create in a chosen
// folder on Linux, macOS and Windows alike. It returns "" when nothing
// usable is left.
//
// Path separators ('/' and '\'), characters Windows forbids (<>:"|?*),
// control characters, invalid UTF-8 and Unicode bidirectional controls
// (which can disguise "txt.exe" as "exe.txt") each become '_'. Leading
// dots and spaces are removed (no hidden files, no "." or ".."), as are
// trailing dots and spaces, which Windows drops. A Windows device name
// (CON, NUL, COM1, LPT1 and so on, with any extension) gets a leading '_'.
// A name longer than 255 bytes is shortened, keeping its extension when
// that is short. The 255 bytes are for the final name: ToDir keeps its
// names 10 bytes shorter still, so that the ".part.meta" file kept next
// to it while it downloads fits as well.
func SafeName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(name, "\uFFFD") {
		switch {
		case r == utf8.RuneError,
			r < 0x20, r == 0x7f, 0x80 <= r && r < 0xa0,
			strings.ContainsRune(`/\<>:"|?*`, r),
			unicode.Is(unicode.Bidi_Control, r),
			r == 0x2028, r == 0x2029, r == 0xfeff:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimLeft(b.String(), ". \t\u00a0")
	s = strings.TrimRight(s, ". \t\u00a0")
	if s == "" {
		return ""
	}
	stem, _, _ := strings.Cut(s, ".")
	if isDeviceName(strings.TrimRight(stem, " ")) {
		s = "_" + s
	}
	return shorten(s, maxNameBytes)
}

// isDeviceName reports whether stem is a reserved Windows device name.
func isDeviceName(stem string) bool {
	u := strings.ToUpper(stem)
	switch u {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(u) >= 4 && (strings.HasPrefix(u, "COM") || strings.HasPrefix(u, "LPT")) {
		switch u[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return true
		}
	}
	return false
}

// shorten cuts s to at most n bytes on a rune boundary, keeping an
// extension of up to 16 bytes.
func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	stem, ext := splitExt(s)
	if len(ext) > 16 || len(ext) >= n {
		stem, ext = s, ""
	}
	// As SafeName trims, so that a second pass changes nothing.
	return strings.TrimRight(cut(stem, n-len(ext)), ". \t\u00a0") + ext
}

// splitExt splits name before its extension, keeping ".tar" with a
// compression extension (".tar.gz") together.
func splitExt(name string) (stem, ext string) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return name, ""
	}
	stem, ext = name[:i], name[i:]
	if j := strings.LastIndexByte(stem, '.'); j > 0 && strings.EqualFold(stem[j:], ".tar") {
		stem, ext = stem[:j], stem[j:]+ext
	}
	return stem, ext
}

// numbered returns name for n == 0, and "stem (n).ext" otherwise, kept to
// maxNameBytes.
func numbered(name string, n int) string {
	return numberedMax(name, n, maxNameBytes)
}

// numberedMax is numbered kept to max bytes.
func numberedMax(name string, n, max int) string {
	if n == 0 {
		return shorten(name, max)
	}
	stem, ext := splitExt(name)
	suffix := " (" + strconv.Itoa(n) + ")"
	if len(ext) > 16 {
		stem, ext = name, ""
	}
	return cut(stem, max-len(suffix)-len(ext)) + suffix + ext
}

// cut returns s cut to at most n bytes on a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
