// Package desktopentry reads and writes freedesktop.org desktop entry
// files: the .desktop files that put programs in application menus,
// register URL schemes and file types, and start programs at login, and
// files in the same format such as mimeapps.list.
//
// File keeps the groups, keys, comments and order of a file, so editing
// and saving one leaves the rest as it was. Entry is a typed view of the
// common keys of an application's [Desktop Entry] group:
//
//	e := desktopentry.Entry{
//		Type: "Application", Name: "Example", Icon: "org.example.App",
//		Exec:       desktopentry.QuoteExec([]string{"/opt/example/bin/example", "%U"}),
//		Categories: []string{"Utility"},
//		MimeType:   []string{"x-scheme-handler/example"},
//	}
//	err := os.WriteFile(path, e.File().Bytes(), 0o644)
//
// Values are escaped as the specification asks (\s, \n, \t, \r, \\, and
// \; in lists). SplitExec and Expand handle the Exec key's quoting and
// field codes.
//
// Group names, keys and locales cannot be escaped. WriteTo leaves out a
// group or key whose name would not read back as itself (a line break in
// it, or "=" in a key); see File.WriteTo. Check names taken from outside
// the program before using them if dropping them is not what you want.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package desktopentry

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// File is a parsed desktop entry file.
type File struct {
	// Header holds comment and blank lines before the first group.
	Header []string
	Groups []*Group
}

// Group is a [Group Name] section.
type Group struct {
	Name  string
	lines []line
}

type line struct {
	key, locale, value string // value is unescaped
	raw                string // comment or blank line when key is ""
}

// Parse reads a desktop entry file. It accepts what the specification
// allows and, leniently, keys before the first group are an error while
// unknown lines are kept as comments.
func Parse(r io.Reader) (*File, error) {
	f := &File{}
	var g *Group
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		s := strings.TrimRight(sc.Text(), "\r")
		if n == 1 {
			s = strings.TrimPrefix(s, "\ufeff")
		}
		t := strings.TrimSpace(s)
		switch {
		case t == "" || t[0] == '#':
			if g == nil {
				f.Header = append(f.Header, s)
			} else {
				g.lines = append(g.lines, line{raw: s})
			}
		case t[0] == '[':
			if !strings.HasSuffix(t, "]") {
				return nil, fmt.Errorf("desktopentry: line %d: bad group header", n)
			}
			g = &Group{Name: t[1 : len(t)-1]}
			f.Groups = append(f.Groups, g)
		default:
			if g == nil {
				return nil, fmt.Errorf("desktopentry: line %d: key outside a group", n)
			}
			k, v, ok := strings.Cut(s, "=")
			if !ok {
				g.lines = append(g.lines, line{raw: s})
				continue
			}
			k = strings.TrimSpace(k)
			loc := ""
			if i := strings.IndexByte(k, '['); i >= 0 && strings.HasSuffix(k, "]") {
				k, loc = strings.TrimSpace(k[:i]), k[i+1:len(k)-1]
			}
			g.lines = append(g.lines, line{key: k, locale: loc, value: Unescape(strings.TrimLeft(v, " \t"))})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return f, nil
}

// ParseBytes is Parse for a byte slice.
func ParseBytes(b []byte) (*File, error) { return Parse(bytes.NewReader(b)) }

// Group returns the named group, or nil.
func (f *File) Group(name string) *Group {
	for _, g := range f.Groups {
		if g.Name == name {
			return g
		}
	}
	return nil
}

// AddGroup returns the named group, adding it at the end if missing.
func (f *File) AddGroup(name string) *Group {
	if g := f.Group(name); g != nil {
		return g
	}
	g := &Group{Name: name}
	f.Groups = append(f.Groups, g)
	return g
}

// RemoveGroup removes the named group.
func (f *File) RemoveGroup(name string) {
	for i, g := range f.Groups {
		if g.Name == name {
			f.Groups = append(f.Groups[:i], f.Groups[i+1:]...)
			return
		}
	}
}

// WriteTo writes the file. Values are escaped. Names are written as they
// are, so a name that would not read back as itself is left out rather
// than written as something else (#430): a group whose name has a line
// break is skipped with its keys, and so is a key that has a line break
// or "=", starts with "[" or "#", or has white space at either end, or
// whose locale has a line break, "=" or "]". A Header line that has a
// line break or is neither blank nor a comment is skipped too. Nothing
// Parse returns is affected, except a name with a carriage return inside
// it.
func (f *File) WriteTo(w io.Writer) (int64, error) {
	var b bytes.Buffer
	for _, h := range f.Header {
		if t := strings.TrimSpace(h); hasLineBreak(h) || t != "" && t[0] != '#' {
			continue
		}
		b.WriteString(h + "\n")
	}
	first := true
	for _, g := range f.Groups {
		if !writableGroup(g.Name) {
			continue
		}
		if !first && !bytes.HasSuffix(b.Bytes(), []byte("\n\n")) {
			b.WriteString("\n")
		}
		first = false
		b.WriteString("[" + g.Name + "]\n")
		for _, l := range g.lines {
			if l.key == "" {
				b.WriteString(l.raw + "\n")
				continue
			}
			if !writableKey(l.key, l.locale) {
				continue
			}
			b.WriteString(l.key)
			if l.locale != "" {
				b.WriteString("[" + l.locale + "]")
			}
			b.WriteString("=" + Escape(l.value) + "\n")
		}
	}
	n, err := w.Write(b.Bytes())
	return int64(n), err
}

func hasLineBreak(s string) bool { return strings.ContainsAny(s, "\r\n") }

// writableGroup reports whether "[name]" reads back as one group header.
func writableGroup(name string) bool { return !hasLineBreak(name) }

// writableKey reports whether "key[locale]=" reads back as one line with
// that key: no line break or "=" in either part, no "]" in the locale,
// and a key that Parse would neither trim nor take for a group header or
// a comment.
func writableKey(key, locale string) bool {
	if strings.ContainsAny(key, "\r\n=") || strings.ContainsAny(locale, "\r\n=]") {
		return false
	}
	return key != "" && key[0] != '[' && key[0] != '#' && strings.TrimSpace(key) == key
}

// Bytes returns the file's text.
func (f *File) Bytes() []byte {
	var b bytes.Buffer
	f.WriteTo(&b)
	return b.Bytes()
}

// Get returns a key's value without a locale, and whether it is set.
func (g *Group) Get(key string) (string, bool) { return g.GetLocale(key, "") }

// GetLocale returns key[locale] exactly.
func (g *Group) GetLocale(key, locale string) (string, bool) {
	for _, l := range g.lines {
		if l.key == key && l.locale == locale {
			return l.value, true
		}
	}
	return "", false
}

// Localized returns the best value of key for a POSIX locale such as
// "de_AT.UTF-8@euro", following the specification's matching order
// (lang_COUNTRY@MODIFIER, lang_COUNTRY, lang@MODIFIER, lang, unlocalised).
func (g *Group) Localized(key, locale string) string {
	if i := strings.IndexByte(locale, '.'); i >= 0 {
		j := strings.IndexByte(locale, '@')
		if j > i {
			locale = locale[:i] + locale[j:]
		} else {
			locale = locale[:i]
		}
	}
	lang, mod, _ := strings.Cut(locale, "@")
	lang, country, _ := strings.Cut(lang, "_")
	var tries []string
	if country != "" && mod != "" {
		tries = append(tries, lang+"_"+country+"@"+mod)
	}
	if country != "" {
		tries = append(tries, lang+"_"+country)
	}
	if mod != "" {
		tries = append(tries, lang+"@"+mod)
	}
	if lang != "" {
		tries = append(tries, lang)
	}
	for _, t := range tries {
		if v, ok := g.GetLocale(key, t); ok {
			return v
		}
	}
	v, _ := g.Get(key)
	return v
}

// Set sets a key's unlocalised value, replacing it in place or adding it
// at the end.
func (g *Group) Set(key, value string) { g.SetLocale(key, "", value) }

// SetLocale sets key[locale].
func (g *Group) SetLocale(key, locale, value string) {
	for i, l := range g.lines {
		if l.key == key && l.locale == locale {
			g.lines[i].value = value
			return
		}
	}
	g.lines = append(g.lines, line{key: key, locale: locale, value: value})
}

// Delete removes a key and all its localised values.
func (g *Group) Delete(key string) {
	out := g.lines[:0]
	for _, l := range g.lines {
		if l.key != key {
			out = append(out, l)
		}
	}
	g.lines = out
}

// Keys lists the group's keys in order, without locales or repeats.
func (g *Group) Keys() []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range g.lines {
		if l.key != "" && !seen[l.key] {
			seen[l.key] = true
			out = append(out, l.key)
		}
	}
	return out
}

// Bool returns a boolean key: true only for "true".
func (g *Group) Bool(key string) bool {
	v, _ := g.Get(key)
	return v == "true"
}

// SetBool sets a boolean key.
func (g *Group) SetBool(key string, v bool) {
	if v {
		g.Set(key, "true")
	} else {
		g.Set(key, "false")
	}
}

// Strings returns a list key, split at unescaped semicolons.
func (g *Group) Strings(key string) []string {
	v, ok := g.Get(key)
	if !ok {
		return nil
	}
	return SplitList(v)
}

// SetStrings sets a list key; an empty list deletes it.
func (g *Group) SetStrings(key string, vs []string) {
	if len(vs) == 0 {
		g.Delete(key)
		return
	}
	g.Set(key, JoinList(vs))
}

// The value stored for a list keeps "\;" for semicolons inside items, so
// that Escape and Unescape leave it alone.

// SplitList splits a list value (as Get returns it) at semicolons not
// escaped as "\;". A trailing semicolon ends the last item.
func SplitList(v string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(v); i++ {
		switch {
		case v[i] == '\\' && i+1 < len(v) && v[i+1] == ';':
			cur.WriteByte(';')
			i++
		case v[i] == ';':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(v[i])
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// JoinList joins items into a list value with a trailing semicolon.
func JoinList(vs []string) string {
	var b strings.Builder
	for _, s := range vs {
		b.WriteString(strings.ReplaceAll(s, ";", `\;`))
		b.WriteByte(';')
	}
	return b.String()
}

// Escape escapes a value for writing: \s for a leading space, \n, \t,
// \r and \\. "\;" is left as it is (see SplitList).
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == ' ' && i == 0:
			b.WriteString(`\s`)
		case c == '\\':
			if i+1 < len(s) && s[i+1] == ';' {
				b.WriteString(`\;`)
				i++
			} else {
				b.WriteString(`\\`)
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Unescape undoes Escape, keeping "\;" for SplitList.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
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
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		case ';':
			b.WriteString(`\;`)
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// ErrExec is returned for a malformed Exec value.
var ErrExec = errors.New("desktopentry: malformed Exec value")

// SplitExec splits an Exec value (as Get returns it) into arguments,
// following the specification's quoting: arguments containing reserved
// characters are double-quoted, with \", \`, \$ and \\ inside quotes.
// Field codes such as %f stay in the arguments; see Expand.
func SplitExec(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	in, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted:
			switch c {
			case '"':
				quoted = false
			case '\\':
				if i+1 < len(s) && strings.IndexByte("\"`$\\", s[i+1]) >= 0 {
					i++
					cur.WriteByte(s[i])
				} else {
					return nil, ErrExec
				}
			default:
				cur.WriteByte(c)
			}
		case c == '"':
			quoted, in = true, true
		case c == ' ' || c == '\t':
			if in {
				args = append(args, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if quoted {
		return nil, ErrExec
	}
	if in {
		args = append(args, cur.String())
	}
	return args, nil
}

// QuoteExec joins arguments into an Exec value, quoting those that need
// it. Field codes (%f, %U, ...) are passed through as they are; a
// literal percent sign must be written "%%". Use QuoteArgs for arguments
// that may contain percent signs, such as paths and URLs.
func QuoteExec(args []string) string {
	var out []string
	for _, a := range args {
		if a != "" && !strings.ContainsAny(a, " \t\n\"'\\><~|&;$*?#()`") {
			out = append(out, a)
			continue
		}
		var b strings.Builder
		b.WriteByte('"')
		for i := 0; i < len(a); i++ {
			if strings.IndexByte("\"`$\\", a[i]) >= 0 {
				b.WriteByte('\\')
			}
			b.WriteByte(a[i])
		}
		b.WriteByte('"')
		out = append(out, b.String())
	}
	return strings.Join(out, " ")
}

// QuoteArgs is QuoteExec for arguments that are all literal, such as a
// program path and its options: each percent sign is doubled so that no
// argument is read as a field code. Append field codes after it:
//
//	exec := desktopentry.QuoteArgs(cmd) + " %U"
//
// A path such as "/opt/50%f/app" given to QuoteExec would have its %f
// replaced by a file name when the entry is launched.
func QuoteArgs(args []string) string {
	esc := make([]string, len(args))
	for i, a := range args {
		esc[i] = strings.ReplaceAll(a, "%", "%%")
	}
	return QuoteExec(esc)
}

// Expand turns an Exec value into a command line for opening targets
// (file paths or URLs). %f and %u take the first target (the command
// would be run once per target), %F and %U all of them; %i becomes
// "--icon <icon>", %c the name, %k the desktop file's path; deprecated
// codes are dropped (an argument made only of them is removed) and %% is
// a percent sign.
//
// Each target becomes exactly one argument; nothing is split again or
// passed to a shell. A target that begins with "-" may still be read as
// an option by the program, so pass absolute paths or URLs.
func Expand(exec string, targets []string, icon, name, path string) ([]string, error) {
	args, err := SplitExec(exec)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range args {
		switch a {
		case "%f", "%u":
			if len(targets) > 0 {
				out = append(out, targets[0])
			}
			continue
		case "%F", "%U":
			out = append(out, targets...)
			continue
		case "%i":
			if icon != "" {
				out = append(out, "--icon", icon)
			}
			continue
		}
		var b strings.Builder
		onlyDeprecated := a != ""
		for i := 0; i < len(a); i++ {
			if a[i] != '%' || i+1 == len(a) {
				b.WriteByte(a[i])
				onlyDeprecated = false
				continue
			}
			i++
			switch a[i] {
			case '%':
				b.WriteByte('%')
			case 'c':
				b.WriteString(name)
			case 'k':
				b.WriteString(path)
			case 'f', 'u':
				if len(targets) > 0 {
					b.WriteString(targets[0])
				}
			case 'd', 'D', 'n', 'N', 'v', 'm':
				continue
			default:
				return nil, ErrExec
			}
			onlyDeprecated = false
		}
		if onlyDeprecated {
			continue
		}
		out = append(out, b.String())
	}
	return out, nil
}
