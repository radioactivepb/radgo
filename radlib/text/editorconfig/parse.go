package editorconfig

import (
	"bytes"
	"strings"
)

// Limits from the EditorConfig spec ("Limits"): longer keys and values
// are ignored, as the cores do. maxSectionName is in glob.go.
const (
	maxKey   = 1024 // UTF-8 bytes
	maxValue = 4096 // UTF-8 bytes
)

type pair struct{ key, value string }

type section struct {
	glob  string
	m     *matcher // compiled on first use
	pairs []pair
}

// file is a parsed .editorconfig file.
type file struct {
	root     bool
	sections []section
}

// isSpace is the ASCII white space the cores trim (C isspace).
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func trim(s string) string {
	for len(s) > 0 && isSpace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isSpace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// parse reads an .editorconfig file. Lines that are neither blank, a
// comment, a section header nor a key=value pair are ignored, so a
// typo never hides the rest of the file. A section's glob is compiled
// the first time a section with properties is matched.
func parse(data []byte) *file {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	f := &file{}
	inSection := false
	for len(data) > 0 {
		var line string
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = string(data[:i]), data[i+1:]
		} else {
			line, data = string(data), nil
		}
		line = trim(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			// An invalid header still ends the section before it: its
			// pairs go to a section that matches nothing, not to the
			// previous one (the cores would add them there).
			sec := section{m: &matcher{}}
			if name, ok := sectionName(line); ok {
				sec = section{glob: name}
			}
			f.sections = append(f.sections, sec)
			inSection = true
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue // not a pair: ignored
		}
		key := strings.ToLower(trim(line[:eq]))
		value := trim(line[eq+1:])
		if key == "" {
			continue
		}
		if !inSection {
			// The preamble holds only root; the cores ignore the rest.
			if key == "root" {
				f.root = strings.EqualFold(value, "true")
			}
			continue
		}
		if len(key) > maxKey || len(value) > maxValue {
			continue
		}
		s := &f.sections[len(f.sections)-1]
		s.pairs = append(s.pairs, pair{key, value})
	}
	return f
}

// sectionName parses a section header the way the cores' SECTCRE
// expression does: after '[' comes at least one character that is
// either an escaped pair "\x" or anything but '\', '#' and ';', up to
// the last ']' such a run reaches. Anything after that ']' is ignored.
func sectionName(line string) (string, bool) {
	end := -1
	for i := 1; i < len(line); i++ {
		switch c := line[i]; c {
		case '\\':
			if i+1 >= len(line) {
				i = len(line)
				continue
			}
			i++ // an escaped pair; its second byte never closes
		case '#', ';':
			i = len(line)
			continue
		case ']':
			if i > 1 {
				end = i
			}
		}
	}
	if end < 0 {
		return "", false
	}
	return line[1:end], true
}

// apply sets in props the properties of every section of f that
// matches name, a slash path relative to f's directory. Later sections
// override earlier ones.
func (f *file) apply(props Properties, name string) {
	for i := range f.sections {
		s := &f.sections[i]
		if len(s.pairs) == 0 {
			continue
		}
		if s.m == nil {
			s.m = compileSection(s.glob)
		}
		if !s.m.match(name) {
			continue
		}
		for _, p := range s.pairs {
			props[p.key] = p.value
		}
	}
}
