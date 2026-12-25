//go:build unix && !darwin

package assoc

import (
	"slices"
	"strings"
)

// mimeapps.list is the user's file, so it is edited as lines rather than
// through desktopentry.File, whose writer normalizes line ends, spacing
// and blank lines: every byte of the other entries stays (#177). Entries
// that named the program before it registered are not restored: removal
// takes them out too.

// addedGroup is the comment under a group header that RegisterContext
// added, so that removal knows to take the group away again once it is
// empty. The suffixes say what else was added with it. This is best
// effort: programs that rewrite the file may drop comments (gio does),
// and then the empty group, and a file radlib made, stay.
const (
	addedGroup      = "# radlib added this group"
	addedAfterBlank = ", after a blank line"
	addedFile       = ", and this file"
	addedTarget     = ", and the file this link points to"
)

// onlySemicolons reports a value without a name in it. Such a value gets
// one semicolon more behind the program ("name;;" for an empty one), which
// removal takes away again: "name;" is a line radlib added, so removal
// takes that line out.
func onlySemicolons(v string) bool { return strings.Trim(v, ";") == "" }

// textFile is a file as lines that keep their own line ends.
type textFile struct {
	lines []textLine
	eol   string // for new lines: the first line end of the file
	isNew bool   // the file was not there before
	link  bool   // it is reached through a symbolic link
}

type textLine struct{ text, eol string }

func splitText(s string) *textFile {
	f := &textFile{}
	for s != "" {
		var l textLine
		if i := strings.IndexByte(s, '\n'); i < 0 {
			l.text, s = s, ""
		} else {
			l.text, l.eol, s = s[:i], "\n", s[i+1:]
			if t, ok := strings.CutSuffix(l.text, "\r"); ok {
				l.text, l.eol = t, "\r\n"
			}
		}
		if f.eol == "" {
			f.eol = l.eol
		}
		f.lines = append(f.lines, l)
	}
	if f.eol == "" {
		f.eol = "\n"
	}
	return f
}

func (f *textFile) String() string {
	var b strings.Builder
	for _, l := range f.lines {
		b.WriteString(l.text + l.eol)
	}
	return b.String()
}

// insert puts a line at index i. A last line without a line end stays
// that way: the line before the new one gets the end instead.
func (f *textFile) insert(i int, text string) {
	l := textLine{text, f.eol}
	if i == len(f.lines) && i > 0 && f.lines[i-1].eol == "" {
		f.lines[i-1].eol, l.eol = f.eol, ""
	}
	f.lines = slices.Insert(f.lines, i, l)
}

// remove undoes insert.
func (f *textFile) remove(i int) {
	if i == len(f.lines)-1 && i > 0 && f.lines[i].eol == "" {
		f.lines[i-1].eol = ""
	}
	f.lines = slices.Delete(f.lines, i, i+1)
}

// trimmed returns line i without surrounding space or a byte order mark.
func (f *textFile) trimmed(i int) string {
	s := f.lines[i].text
	if i == 0 {
		s = strings.TrimPrefix(s, "\ufeff")
	}
	return strings.TrimSpace(s)
}

// header returns the group line i starts, if it is a group header.
func (f *textFile) header(i int) (string, bool) {
	s := f.trimmed(i)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return "", false
	}
	return s[1 : len(s)-1], true
}

// entry splits line i into its key and value; head is the text before
// the value, as it was written.
func (f *textFile) entry(i int) (key, head, value string, ok bool) {
	s := f.trimmed(i)
	if s == "" || s[0] == '#' || s[0] == '[' || !strings.Contains(s, "=") {
		return "", "", "", false
	}
	key, _, _ = strings.Cut(s, "=")
	text := f.lines[i].text
	n := strings.IndexByte(text, '=') + 1
	for n < len(text) && (text[n] == ' ' || text[n] == '\t') {
		n++
	}
	return strings.TrimSpace(key), text[:n], text[n:], true
}

// entries calls fn for every key line of the groups with this name, from
// the last to the first, so that fn may remove the line.
func (f *textFile) entries(group string, fn func(i int, key, head, value string)) {
	in := make([]bool, len(f.lines))
	cur := false
	for i := range f.lines {
		if name, ok := f.header(i); ok {
			cur = name == group
		}
		in[i] = cur
	}
	for i := len(f.lines) - 1; i >= 0; i-- {
		if !in[i] {
			continue
		}
		if key, head, value, ok := f.entry(i); ok {
			fn(i, key, head, value)
		}
	}
}

// listItems splits a value as written at semicolons not escaped as "\;".
// Joining the parts with ";" gives the value again.
func listItems(v string) []string {
	var out []string
	start := 0
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case ';':
			out = append(out, v[start:i])
			start = i + 1
		}
	}
	return append(out, v[start:])
}

// drop takes desktop out of the lists of a group's keys: those naming
// one of the types mimes, or all of them when mimes is nil. A line left
// with nothing is removed.
func (f *textFile) drop(group, desktop string, mimes []string) {
	f.entries(group, func(i int, key, head, value string) {
		if mimes != nil && !slices.ContainsFunc(mimes, func(m string) bool { return sameType(key, m) }) {
			return
		}
		items := listItems(value)
		n := len(items)
		items = slices.DeleteFunc(items, func(s string) bool { return s == desktop })
		if len(items) == n {
			return
		}
		v := strings.Join(items, ";")
		if v != "" {
			if onlySemicolons(v) {
				v = v[1:]
			}
			f.lines[i].text = head + v
		} else {
			f.remove(i)
		}
	})
}

// promote makes desktop the first item of every list in the group whose
// key match accepts, keeping the others after it, and reports whether
// there was such a list.
func (f *textFile) promote(group, desktop string, match func(key string) bool) (found bool) {
	f.entries(group, func(i int, k, head, value string) {
		if !match(k) {
			return
		}
		found = true
		items := listItems(value)
		if items[0] == desktop {
			return
		}
		items = slices.DeleteFunc(items, func(s string) bool { return s == desktop })
		v := strings.Join(items, ";")
		if onlySemicolons(v) {
			v += ";"
		}
		f.lines[i].text = head + desktop + ";" + v
	})
	return found
}

// prepend makes desktop the first item of the key's list in the group,
// keeping the others after it, and adds the key or group if missing.
func (f *textFile) prepend(group, key, desktop string) {
	if f.promote(group, desktop, func(k string) bool { return k == key }) {
		return
	}
	line := key + "=" + desktop + ";"
	for i := range f.lines {
		if name, ok := f.header(i); !ok || name != group {
			continue
		}
		// After the group's last key, else after its header.
		at := i + 1
		if at < len(f.lines) && strings.HasPrefix(f.trimmed(at), addedGroup) {
			at++
		}
		for j := at; j < len(f.lines); j++ {
			if _, ok := f.header(j); ok {
				break
			}
			if _, _, _, ok := f.entry(j); ok {
				at = j + 1
			}
		}
		f.insert(at, line)
		return
	}
	mark := addedGroup
	switch n := len(f.lines); {
	case n == 0:
		switch {
		case f.isNew && f.link:
			mark += addedTarget
		case f.isNew:
			mark += addedFile
		}
	case f.trimmed(n-1) != "":
		f.insert(n, "")
		mark += addedAfterBlank
	}
	for _, s := range []string{"[" + group + "]", mark, line} {
		f.insert(len(f.lines), s)
	}
}

// prune removes the groups RegisterContext added that are empty again,
// and reports whether that leaves nothing of a file it created. A file
// behind a link counts only if radlib created it behind that link: one
// the user has since moved there is theirs.
func (f *textFile) prune() (removeFile bool) {
	for i := len(f.lines) - 2; i >= 0; i-- {
		if i+1 >= len(f.lines) {
			continue
		}
		if _, ok := f.header(i); !ok {
			continue
		}
		mark, ok := strings.CutPrefix(f.trimmed(i+1), addedGroup)
		if !ok {
			continue
		}
		empty := true
		for j := i + 2; j < len(f.lines) && empty; j++ {
			if _, ok := f.header(j); ok {
				break
			}
			empty = f.trimmed(j) == ""
		}
		if !empty {
			continue
		}
		f.remove(i + 1)
		f.remove(i)
		switch {
		case mark == addedAfterBlank && i > 0 && f.trimmed(i-1) == "":
			f.remove(i - 1)
		case mark == addedFile && !f.link, mark == addedTarget && f.link:
			removeFile = len(f.lines) == 0
		}
	}
	return removeFile
}
