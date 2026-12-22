package mailmsg

import (
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/idna"
)

const (
	// lineWidth is the line length a header aims for (RFC 5322 section
	// 2.1.1: 78 characters, without the CRLF).
	lineWidth = 78
	// encodedLineWidth is the limit for a header line that holds an
	// encoded word (RFC 2047 section 2).
	encodedLineWidth = 76
	// maxLine is the hard line limit of RFC 5322, without the CRLF.
	maxLine = 998
	// maxWord is the longest encoded word RFC 2047 allows.
	maxWord = 75
	// minWord is the shortest encoded word worth starting on a line that
	// already has text; below it the word goes to a new line.
	minWord = 24
)

// field builds one header field, folding it at the spaces between atoms
// so lines stay within lineWidth, or encodedLineWidth for lines with an
// encoded word, where the atoms allow.
type field struct {
	b       strings.Builder
	col     int  // characters on the current line
	start   int  // col after "Name:", where no fold may come
	encoded bool // the current line may hold an encoded word
	tooBig  bool
}

func newField(name string) *field {
	f := &field{}
	f.b.WriteString(name)
	f.b.WriteByte(':')
	f.col = len(name) + 1
	f.start = f.col
	return f
}

// fold starts a new line.
func (f *field) fold() {
	f.b.WriteString("\r\n")
	f.col = 0
	f.encoded = false
}

// atom adds s, which must not be split, after a space; it folds first
// when s does not fit on the current line.
func (f *field) atom(s string) {
	// Text that only looks like an encoded word counts as one.
	encoded := strings.Contains(s, "=?")
	limit := lineWidth
	if f.encoded || encoded {
		limit = encodedLineWidth
	}
	if f.col > f.start && f.col+1+len(s) > limit {
		f.fold()
	}
	f.encoded = f.encoded || encoded
	f.b.WriteByte(' ')
	f.b.WriteString(s)
	f.col += 1 + len(s)
	if f.col > maxLine {
		f.tooBig = true
	}
}

// glue adds s straight after the last atom, with no space and no fold
// (the ";" after a parameter).
func (f *field) glue(s string) {
	f.b.WriteString(s)
	f.col += len(s)
	if f.col > maxLine {
		f.tooBig = true
	}
}

// room returns how many characters of an encoded word fit after a space
// on the current line.
func (f *field) room() int { return encodedLineWidth - f.col - 1 }

// words adds s as RFC 2047 encoded words, each sized to fit its line.
func (f *field) words(s string) {
	b := useB(s)
	for s != "" {
		n := f.room()
		if n < minWord && f.col > f.start {
			f.fold()
			n = f.room()
		}
		n = min(max(n, minWord), maxWord)
		w, rest := encodeWord(s, n, b)
		f.atom(w)
		s = rest
	}
}

// String returns the field with its CRLF.
func (f *field) String() string { return f.b.String() + "\r\n" }

// useB reports whether B (base64) encoding is shorter than Q for s.
func useB(s string) bool {
	q := 0
	for i := 0; i < len(s); i++ {
		if qSafe(s[i]) || s[i] == ' ' {
			q++
		} else {
			q += 3
		}
	}
	return base64.StdEncoding.EncodedLen(len(s)) < q
}

// qSafe reports whether b may stand for itself in a Q-encoded word
// anywhere, phrases included (RFC 2047 section 5, rule 3).
func qSafe(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' ||
		b == '!' || b == '*' || b == '+' || b == '-' || b == '/'
}

const upperHex = "0123456789ABCDEF"

// encodeWord encodes the longest prefix of s, whole runes only, that
// makes an encoded word of at most n characters, and returns the word
// and the rest of s. It takes at least one rune.
func encodeWord(s string, n int, b bool) (word, rest string) {
	const pre, post = "=?utf-8?q?", "?="
	budget := n - len(pre) - len(post)
	i := 0
	if b {
		// 4 characters for each 3 bytes.
		maxBytes := budget / 4 * 3
		for i < len(s) {
			_, size := utf8.DecodeRuneInString(s[i:])
			if i > 0 && i+size > maxBytes {
				break
			}
			i += size
		}
		return "=?utf-8?b?" + base64.StdEncoding.EncodeToString([]byte(s[:i])) + post, s[i:]
	}
	var w strings.Builder
	w.WriteString(pre)
	used := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		cost := 0
		for _, c := range []byte(s[i : i+size]) {
			if qSafe(c) || c == ' ' {
				cost++
			} else {
				cost += 3
			}
		}
		if i > 0 && used+cost > budget {
			break
		}
		for _, c := range []byte(s[i : i+size]) {
			switch {
			case c == ' ':
				w.WriteByte('_')
			case qSafe(c):
				w.WriteByte(c)
			default:
				w.WriteByte('=')
				w.WriteByte(upperHex[c>>4])
				w.WriteByte(upperHex[c&15])
			}
		}
		used += cost
		i += size
	}
	w.WriteString(post)
	return w.String(), s[i:]
}

// checkText refuses invalid UTF-8, control characters other than tab
// (C0, DEL and C1, such as U+0085) and the line and paragraph
// separators U+2028 and U+2029 in a header value or display name.
func checkText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\t' && unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// checkFilename is checkText plus no bidi embedding, override or
// isolate characters (U+202A to U+202E, U+2066 to U+2069), which can
// make a name show as another ("invoice\u202Efdp.exe" shows as
// "invoiceexe.pdf").
func checkFilename(s string) bool {
	return checkText(s) && !hasBidiControl(s)
}

// hasBidiControl reports whether s has a bidi embedding, override or
// isolate character (U+202A to U+202E, U+2066 to U+2069).
func hasBidiControl(s string) bool {
	for _, r := range s {
		if 0x202a <= r && r <= 0x202e || 0x2066 <= r && r <= 0x2069 {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// unstructured adds an unstructured value such as Subject. Plain ASCII
// is folded at single spaces; anything else, and with encodeLong a word
// too long for a line, becomes encoded words. A value with "=?" is
// encoded too, so readers do not decode text that only looks encoded.
func (f *field) unstructured(v string, encodeLong bool) {
	if v == "" {
		return
	}
	// Extra fields may be structured (a URL in List-Unsubscribe), so for
	// them only text with both "=?" and "?=" counts as looking encoded.
	looksEncoded := strings.Contains(v, "=?") && (encodeLong || strings.Contains(v, "?="))
	plain := isASCII(v) && !looksEncoded
	if plain && encodeLong {
		// Each piece between fold points must fit a line; pieces joined
		// by double spaces or tabs cannot be folded apart.
		for _, w := range splitFoldable(v) {
			if len(w) > lineWidth-1 {
				plain = false
				break
			}
		}
	}
	if !plain {
		f.words(v)
		return
	}
	// Split at single spaces between non-blank characters only: readers
	// unfold by joining the lines with one space, so a fold next to
	// other white space would lose some of it.
	parts := splitFoldable(v)
	for i, p := range parts {
		if i == 0 {
			f.b.WriteByte(' ')
			f.b.WriteString(p)
			f.col += 1 + len(p)
			if f.col > maxLine {
				f.tooBig = true
			}
			continue
		}
		f.atom(p)
	}
}

// splitFoldable splits s at each space that has a character other than
// space or tab on both sides.
func splitFoldable(s string) []string {
	var parts []string
	last := 0
	for i := 1; i < len(s)-1; i++ {
		if s[i] == ' ' && !isWSP(s[i-1]) && !isWSP(s[i+1]) {
			parts = append(parts, s[last:i])
			last = i + 1
		}
	}
	return append(parts, s[last:])
}

func isWSP(c byte) bool { return c == ' ' || c == '\t' }

// address is a checked address: its RFC 5321 form for the envelope and
// its parts for the header.
type address struct {
	name   string // display name, checked
	spec   string // local@domain, domain in ASCII, local part quoted when needed
	utf8   bool   // the local part is not ASCII
	domain string // ASCII domain
}

// checkAddress checks a and converts its domain to ASCII.
func checkAddress(a *mail.Address) (address, error) {
	if a == nil {
		return address{}, fmt.Errorf("%w: nil address", ErrInvalidAddress)
	}
	if !checkText(a.Name) || hasBidiControl(a.Name) {
		return address{}, fmt.Errorf("%w: control character, bidi control or invalid UTF-8 in name %q", ErrInvalidAddress, a.Name)
	}
	s := a.Address
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 || !utf8.ValidString(s) {
		return address{}, fmt.Errorf("%w: %q", ErrInvalidAddress, s)
	}
	local, domain := s[:at], s[at+1:]
	if len(local) > 64 || len(s) > 254 {
		// RFC 5321 section 4.5.3.1.
		return address{}, fmt.Errorf("%w: %q is too long", ErrInvalidAddress, s)
	}
	for _, r := range local {
		// Only dot-atom characters and visible UTF-8: a local part that
		// needs quoting for any other reason is almost always a mistake,
		// such as a joined list "a@b.example,c@d.example" or an address
		// already quoted, and would reach another mailbox. Unicode
		// controls, format characters (such as U+202E, which reverses
		// how the rest shows) and spaces are refused as well.
		if r < utf8.RuneSelf && r != '.' && !atext(byte(r)) ||
			r >= utf8.RuneSelf && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Z)) {
			return address{}, fmt.Errorf("%w: %q in the local part of %q", ErrInvalidAddress, r, s)
		}
	}
	for i := 0; i < len(domain); i++ {
		if c := domain[i]; c <= ' ' || c == 0x7f {
			return address{}, fmt.Errorf("%w: control character or space in %q", ErrInvalidAddress, s)
		}
	}
	if !isASCII(domain) {
		d, err := idna.Lookup.ToASCII(domain)
		if err != nil {
			return address{}, fmt.Errorf("%w: domain %q: %v", ErrInvalidAddress, domain, err)
		}
		domain = d
	}
	// Address.String quotes the local part where needed; parsing it back
	// must give the same address, which refuses anything net/mail cannot
	// read (unbalanced quotes, bad domains, brackets).
	spec := (&mail.Address{Address: local + "@" + domain}).String()
	p, err := mail.ParseAddress(spec)
	if err != nil || p.Address != local+"@"+domain || p.Name != "" {
		return address{}, fmt.Errorf("%w: %q", ErrInvalidAddress, s)
	}
	return address{
		name:   a.Name,
		spec:   spec[1 : len(spec)-1],
		utf8:   !isASCII(local),
		domain: domain,
	}, nil
}

// atext reports whether c is an RFC 5322 atext character.
func atext(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
		strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0
}

// quotable reports whether an ASCII display name can be written as a
// quoted string on one line.
func quotable(name string) bool {
	return isASCII(name) && !strings.Contains(name, "=?") && len(name) <= 60 &&
		!strings.Contains(name, "  ") && !strings.ContainsRune(name, '\t') &&
		strings.TrimSpace(name) == name
}

// addresses adds a comma-separated address list.
func (f *field) addresses(list []address) {
	for i, a := range list {
		switch {
		case a.name == "":
		case quotable(a.name):
			f.atom(quote(a.name))
		default:
			f.words(a.name)
		}
		spec := "<" + a.spec + ">"
		if i < len(list)-1 {
			spec += ","
		}
		f.atom(spec)
	}
}

// quote returns s as an RFC 5322 quoted string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

// checkID checks a message or content ID given without angle brackets:
// printable ASCII with no space, angle bracket or quote, and an "@" not
// at either end.
func checkID(id string) error {
	at := strings.IndexByte(id, '@')
	if at <= 0 || at == len(id)-1 || len(id) > 900 {
		return fmt.Errorf("%w: ID %q", ErrInvalidHeader, id)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= ' ' || c >= 0x7f || c == '<' || c == '>' || c == '"' || c == '\\' || c == '(' || c == ')' {
			return fmt.Errorf("%w: ID %q", ErrInvalidHeader, id)
		}
	}
	return nil
}

// checkName checks a header field name: printable ASCII other than ':'
// (RFC 5322 section 2.2).
func checkName(name string) error {
	if name == "" || len(name) > 76 {
		return fmt.Errorf("%w: name %q", ErrInvalidHeader, name)
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c <= ' ' || c >= 0x7f || c == ':' {
			return fmt.Errorf("%w: name %q", ErrInvalidHeader, name)
		}
	}
	return nil
}

// attrChar reports whether c may stand for itself in an RFC 2231
// extended value.
func attrChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
		strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

// tokenChar reports whether c may appear in an RFC 2045 token.
func tokenChar(c byte) bool {
	return c > ' ' && c < 0x7f && strings.IndexByte(`()<>@,;:\"/[]?=`, c) < 0
}

// filenameParams returns the parameters that carry a file name: one
// "filename" parameter when it is short ASCII, else RFC 2231 sections
// ("filename*0*=utf-8”...", "filename*1*=...") of at most about 70
// characters each.
func filenameParams(attr, name string) []string {
	// A name with "=?" goes in RFC 2231 form: mail programs decode RFC
	// 2047 words in a quoted filename, which would let ASCII text carry
	// any character.
	if isASCII(name) && checkText(name) && !strings.ContainsRune(name, '\t') && !strings.Contains(name, "=?") {
		p := attr + "=" + quote(name)
		if len(p) <= lineWidth-1 {
			return []string{p}
		}
	}
	// Percent-encode, cut at rune boundaries into sections that keep
	// each parameter, with its ";", within the line width.
	var params []string
	var cur strings.Builder
	prefix := func(n int) string {
		if n == 0 {
			return attr + "*0*=utf-8''"
		}
		return fmt.Sprintf("%s*%d*=", attr, n)
	}
	for i := 0; i < len(name); {
		_, size := utf8.DecodeRuneInString(name[i:])
		var enc strings.Builder
		for _, c := range []byte(name[i : i+size]) {
			if attrChar(c) {
				enc.WriteByte(c)
			} else {
				enc.WriteByte('%')
				enc.WriteByte(upperHex[c>>4])
				enc.WriteByte(upperHex[c&15])
			}
		}
		pre := prefix(len(params))
		if cur.Len() > 0 && len(pre)+cur.Len()+enc.Len() > lineWidth-3 {
			params = append(params, pre+cur.String())
			cur.Reset()
		}
		cur.WriteString(enc.String())
		i += size
	}
	if len(params) == 0 && len(attr)+len("*=utf-8''")+cur.Len() <= lineWidth-3 {
		// One section: no number.
		return []string{attr + "*=utf-8''" + cur.String()}
	}
	return append(params, prefix(len(params))+cur.String())
}

// params adds "; p" for each parameter, folding before a parameter that
// does not fit.
func (f *field) params(ps []string) {
	for _, p := range ps {
		f.glue(";")
		f.atom(p)
	}
}

// nameParam returns the Content-Type "name" parameter for a file name:
// quoted ASCII, or RFC 2047 encoded words inside quotes, which RFC 2047
// does not allow in parameters but which Outlook reads and other mail
// programs write. The words are separated by spaces, where the line may
// be folded.
func nameParam(name string) []string {
	if isASCII(name) && !strings.Contains(name, "=?") && !strings.ContainsRune(name, '\t') {
		return []string{"name=" + quote(name)}
	}
	b := useB(name)
	var words []string
	first := true
	for name != "" {
		var w string
		w, name = encodeWord(name, 60, b)
		if first {
			w = `name="` + w
			first = false
		}
		words = append(words, w)
	}
	words[len(words)-1] += `"`
	return words
}

// renderParam renders one parameter, quoting a value that is not a
// token.
func renderParam(k, v string) string {
	ok := v != ""
	for i := 0; i < len(v); i++ {
		if !tokenChar(v[i]) {
			ok = false
			break
		}
	}
	if ok {
		return k + "=" + v
	}
	return k + "=" + quote(v)
}
