// Package vcard reads and writes vCard contact files: versions 2.1 (the
// Internet Mail Consortium's vCard 2.1, still what phones send over
// Bluetooth PBAP), 3.0 (RFC 2425 and RFC 2426) and 4.0 (RFC 6350).
//
// A Card keeps its properties in file order with their groups and
// parameters, so reading a card and writing it back keeps what the
// package does not interpret. One value can come back changed: in a 2.1
// card, a backslash and n that look like an escape, as in C:\new, are
// written as a line break (see Card.WriteTo). Property has helpers for the common value
// shapes (Text, Components, Values, Data) and for TYPE parameters,
// including vCard 2.1's bare ones such as TEL;CELL.
//
//	dec := vcard.NewDecoder(r, nil)
//	for {
//		c, err := dec.Decode()
//		if err == io.EOF {
//			break
//		}
//		if err != nil {
//			return err // a *SyntaxError skips one card; Decode may be called again
//		}
//		for _, tel := range c.All("TEL") {
//			fmt.Println(c.FormattedName(), tel.Text(), tel.Types())
//		}
//	}
//
// Writing:
//
//	c := vcard.New("4.0")
//	c.AddText("FN", "Ada Lovelace")
//	c.Add(&vcard.Property{Name: "TEL", Params: vcard.Params{"TYPE": {"cell"}}, Value: "+44 20 7946 0000"})
//	_, err := c.WriteTo(w)
//
// Decoding undoes line folding, vCard 2.1 quoted-printable and CHARSET
// (any label the WHATWG Encoding Standard knows, through text/textenc),
// so Property.Value is always UTF-8. Backslash escapes are left in
// Value; Text, Components and Values remove them. BASE64 and ENCODING=b
// values stay encoded in Value; Data decodes them.
//
// Not supported: vCard 2.1 nested cards (AGENT with an embedded
// BEGIN:VCARD), whose lines are skipped; xCard and jCard. Lines outside
// BEGIN:VCARD and END:VCARD are ignored.
//
// Every limit on untrusted input has a DefaultMax constant and an
// Options field; going over one returns an error wrapping ErrTooLarge.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Reading is compared, property by property, with Evolution's
// libebook-contacts 3.52, Python's vobject 0.9.13 and ical.js, on the
// exports of Android, iPhone, Outlook, Gmail, Lotus Notes, Thunderbird
// and others that ez-vcard keeps as samples, on the property examples of
// RFC 6350, and on hard cases. The values differ where those keep a
// backslash that is an escape, a carriage return before a 2.1 line break,
// or split N and ORG their own way. What WriteTo writes from those files,
// and in each version, is read back by libebook-contacts and vobject.
// Not tried by importing into a phone.
package vcard

import (
	"encoding/base64"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// Errors returned by the package. Errors about limits wrap ErrTooLarge.
var (
	// ErrTooLarge means the input went over one of the Options limits.
	ErrTooLarge = errors.New("vcard: input too large")
	// ErrNotBase64 means Data was called on a property whose value is
	// neither marked as base64 (ENCODING=b or ENCODING=BASE64) nor a
	// base64 data: URI.
	ErrNotBase64 = errors.New("vcard: value is not base64 encoded")
)

// SyntaxError reports a malformed line inside a card, or a card that
// does not end before the input does.
type SyntaxError struct {
	Line int    // 1-based physical line number where the problem was found
	Msg  string // what was wrong
}

func (e *SyntaxError) Error() string {
	return "vcard: line " + strconv.Itoa(e.Line) + ": " + e.Msg
}

// Params holds a property's parameters. Keys are upper case; each key
// may have several values, in the order they appeared. vCard 2.1 bare
// parameters are stored under the key they imply: QUOTED-PRINTABLE,
// BASE64, 7BIT and 8BIT under ENCODING, everything else under TYPE.
//
// A list of quoted values (TYPE="home","voice") gives one entry each; a
// list without quotes (TYPE=home,voice) stays one value, which
// Property.Types splits.
type Params map[string][]string

// Get returns the first value of the parameter key (any case), or "".
func (p Params) Get(key string) string {
	if v := p[strings.ToUpper(key)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Property is one content line of a card, such as TEL;TYPE=cell:+1 555.
type Property struct {
	// Group is the optional group prefix ("item1" in item1.TEL), case kept.
	Group string
	// Name is the property name in upper case, such as "TEL" or "X-ABLABEL".
	Name string
	// Params holds the parameters; nil means none.
	Params Params
	// Value is the value as UTF-8 text with transfer encodings other than
	// base64 undone but backslash escapes kept, so structured values can
	// still be split. Use Text, Components or Values to read it.
	Value string
}

// Text returns Value with backslash escapes removed: \n and \N become a
// newline, and \, \; \: and \\ become the character. A backslash before
// anything else is not an escape and stays, so C:\dir written without
// escaping, as vCard 2.1 allows, is read as it stands. Line breaks a 2.1
// card sends as =0D=0A are "\n" too: the decoder drops the CR.
func (p *Property) Text() string { return unescape(p.Value) }

// Components splits a structured value such as N or ADR on unescaped
// semicolons and unescapes each part.
func (p *Property) Components() []string { return splitUnescape(p.Value, ';') }

// Values splits a list value such as CATEGORIES or NICKNAME on unescaped
// commas and unescapes each part.
func (p *Property) Values() []string { return splitUnescape(p.Value, ',') }

// Types returns the TYPE parameter values in lower case, with
// comma-separated lists split (TYPE=home,voice) and duplicates removed,
// in order of appearance. vCard 2.1 bare types (TEL;CELL) are included.
func (p *Property) Types() []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range p.Params["TYPE"] {
		for _, t := range strings.Split(v, ",") {
			t = strings.ToLower(strings.TrimSpace(t))
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

// HasType reports whether t (any case) is one of the property's types.
func (p *Property) HasType(t string) bool {
	t = strings.ToLower(t)
	for _, x := range p.Types() {
		if x == t {
			return true
		}
	}
	return false
}

// Data decodes an embedded binary value, such as a PHOTO: a base64 value
// (ENCODING=b in vCard 3.0, ENCODING=BASE64 in vCard 2.1) or a
// base64 data: URI, the vCard 4.0 form. It returns ErrNotBase64 for any
// other value, such as the URL of a picture or a data: URI that is not
// base64.
func (p *Property) Data() ([]byte, error) {
	s := p.Value
	switch strings.ToUpper(p.Params.Get("ENCODING")) {
	case "B", "BASE64":
	case "":
		var ok bool
		if s, ok = dataURI(p.Text()); !ok {
			return nil, ErrNotBase64
		}
	default:
		return nil, ErrNotBase64
	}
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		if b2, err2 := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "=")); err2 == nil {
			return b2, nil
		}
		return nil, errors.New("vcard: bad base64 value: " + err.Error())
	}
	return b, nil
}

// dataURI returns the payload of a base64 data: URI (RFC 2397), and
// whether s is one.
func dataURI(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 5 || !strings.EqualFold(s[:5], "data:") {
		return "", false
	}
	head, payload, ok := strings.Cut(s[5:], ",")
	const b64 = ";base64"
	if !ok || len(head) < len(b64) || !strings.EqualFold(head[len(head)-len(b64):], b64) {
		return "", false
	}
	return payload, true
}

// Card is one vCard. The zero value is an empty card; New adds the
// VERSION property that a written card needs. A Card is not safe for
// concurrent modification.
type Card struct {
	// Properties in file order, excluding BEGIN and END.
	Properties []*Property
}

// New returns a card whose only property is VERSION:version, such as
// "3.0" or "4.0".
func New(version string) *Card {
	return &Card{Properties: []*Property{{Name: "VERSION", Value: version}}}
}

// Get returns the first property called name (any case), or nil. When
// several properties share a name, the one with PREF=1 (4.0) or
// TYPE=pref (2.1, 3.0) is not preferred here; use All and pick.
func (c *Card) Get(name string) *Property {
	name = strings.ToUpper(name)
	for _, p := range c.Properties {
		if p.Name == name {
			return p
		}
	}
	return nil
}

// All returns every property called name (any case), in order. The
// slice is new; the properties are the card's own.
func (c *Card) All(name string) []*Property {
	name = strings.ToUpper(name)
	var out []*Property
	for _, p := range c.Properties {
		if p.Name == name {
			out = append(out, p)
		}
	}
	return out
}

// Text returns the unescaped text of the first property called name,
// or "" if there is none.
func (c *Card) Text(name string) string {
	if p := c.Get(name); p != nil {
		return p.Text()
	}
	return ""
}

// Add appends p. Its Name is upper-cased.
func (c *Card) Add(p *Property) {
	p.Name = strings.ToUpper(p.Name)
	c.Properties = append(c.Properties, p)
}

// AddText appends a property called name whose value is text, escaped
// as a vCard text value.
func (c *Card) AddText(name, text string) {
	c.Add(&Property{Name: name, Value: EscapeText(text)})
}

// Remove deletes every property called name (any case) and returns how
// many it removed.
func (c *Card) Remove(name string) int {
	name = strings.ToUpper(name)
	out := c.Properties[:0]
	for _, p := range c.Properties {
		if p.Name != name {
			out = append(out, p)
		}
	}
	n := len(c.Properties) - len(out)
	for i := len(out); i < len(c.Properties); i++ {
		c.Properties[i] = nil
	}
	c.Properties = out
	return n
}

// Version returns the VERSION property's value, such as "2.1", or "".
func (c *Card) Version() string { return strings.TrimSpace(c.Text("VERSION")) }

// Name is the structured N property.
type Name struct {
	Family, Given, Additional, Prefix, Suffix string
}

// Name returns the card's N property split into its parts. Parts with
// several values (Additional = "Ann,Marie") are kept joined with commas.
func (c *Card) Name() Name {
	p := c.Get("N")
	if p == nil {
		return Name{}
	}
	f := splitRaw(p.Value, ';')
	get := func(i int) string {
		if i < len(f) {
			return strings.TrimSpace(unescape(f[i]))
		}
		return ""
	}
	return Name{get(0), get(1), get(2), get(3), get(4)}
}

// FormattedName returns the name to show for the card: FN if it is set,
// otherwise "Prefix Given Additional Family Suffix" from N, otherwise
// ORG's first component, otherwise "".
func (c *Card) FormattedName() string {
	if s := strings.TrimSpace(c.Text("FN")); s != "" {
		return s
	}
	n := c.Name()
	var parts []string
	for _, s := range []string{n.Prefix, n.Given, n.Additional, n.Family, n.Suffix} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	if p := c.Get("ORG"); p != nil {
		if comp := p.Components(); len(comp) > 0 {
			return strings.TrimSpace(comp[0])
		}
	}
	return ""
}

// EscapeText escapes s for use as a vCard text Value: backslash,
// comma, semicolon and newlines.
func EscapeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; ch {
		case '\\':
			b.WriteString(`\\`)
		case ',':
			b.WriteString(`\,`)
		case ';':
			b.WriteString(`\;`)
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteString(`\n`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// JoinComponents builds a structured value (N, ADR) from parts,
// escaping each with EscapeText and joining them with semicolons.
func JoinComponents(parts ...string) string {
	esc := make([]string, len(parts))
	for i, p := range parts {
		esc[i] = EscapeText(p)
	}
	return strings.Join(esc, ";")
}

func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n', 'N':
			b.WriteByte('\n')
		case '\\', ',', ';', ':':
			b.WriteByte(s[i])
		default: // not an escape: keep the backslash too
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// splitRaw splits s on sep where sep is not escaped by a backslash.
func splitRaw(s string, sep byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func splitUnescape(s string, sep byte) []string {
	f := splitRaw(s, sep)
	for i := range f {
		f[i] = unescape(f[i])
	}
	return f
}

func sortedKeys(p Params) []string {
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
