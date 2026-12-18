package mimeinfo

import (
	"bytes"
	"encoding/binary"
)

// section is one "[priority:type]" block of the magic file: the type
// matches when any of its top-level rules does.
type section struct {
	priority int
	mime     string
	rules    []*matchlet
}

// matchlet is one rule: value (under mask) at one of the offsets start
// to start+rng-1. It matches when that holds and, if it has children,
// one of them matches too.
type matchlet struct {
	start, rng  int
	value, mask []byte
	children    []*matchlet
}

const magicHeader = "MIME-Magic\x00\n"

var littleEndian = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

// parseMagic reads a magic file. It returns the sections, the types
// marked __NOMAGIC__, and the number of bytes of a file the rules look
// at. A section with a malformed rule is dropped and parsing goes on at
// the next line starting with "["; the error then wraps ErrFormat. Over
// a count limit, nothing is returned and the error wraps ErrTooLarge.
func parseMagic(b []byte) (secs []section, noMagic []string, size int, err error) {
	if !bytes.HasPrefix(b, []byte(magicHeader)) {
		return nil, nil, 0, ErrFormat
	}
	p := &magicParser{b: b, i: len(magicHeader)}
	total := 0
	for p.i < len(p.b) {
		if p.b[p.i] != '[' {
			err = ErrFormat
			p.skipSection()
			continue
		}
		s, nomagic, ok := p.section()
		if !ok {
			err = ErrFormat
			p.skipSection()
			continue
		}
		if nomagic {
			noMagic = append(noMagic, s.mime)
		}
		if len(s.rules) == 0 {
			continue
		}
		if len(secs) == maxSections {
			return nil, nil, 0, ErrTooLarge
		}
		total += p.count
		if total > maxMatchlets {
			return nil, nil, 0, ErrTooLarge
		}
		secs = append(secs, s)
		size = max(size, p.size)
	}
	return secs, noMagic, size, err
}

type magicParser struct {
	b     []byte
	i     int
	count int // rules in the current section
	size  int // bytes the current section looks at
}

// skipSection moves to the next line that starts with "[".
func (p *magicParser) skipSection() {
	j := bytes.Index(p.b[p.i:], []byte("\n["))
	if j < 0 {
		p.i = len(p.b)
		return
	}
	p.i += j + 1
}

// number reads a decimal number of at most lim.
func (p *magicParser) number(lim int) (int, bool) {
	n, start := 0, p.i
	for p.i < len(p.b) && p.b[p.i] >= '0' && p.b[p.i] <= '9' {
		n = n*10 + int(p.b[p.i]-'0')
		if n > lim {
			return 0, false
		}
		p.i++
	}
	return n, p.i > start
}

func (p *magicParser) byte(c byte) bool {
	if p.i < len(p.b) && p.b[p.i] == c {
		p.i++
		return true
	}
	return false
}

func (p *magicParser) section() (s section, nomagic, ok bool) {
	p.i++ // '['
	pri, ok := p.number(100)
	if !ok || !p.byte(':') {
		return s, false, false
	}
	end := bytes.IndexByte(p.b[p.i:], ']')
	if end < 0 || end > 255 {
		return s, false, false
	}
	s.priority = pri
	s.mime = clean(string(p.b[p.i : p.i+end]))
	p.i += end + 1
	if !p.byte('\n') || s.mime == "" {
		return s, false, false
	}
	p.count, p.size = 0, 0
	var stack []*matchlet // stack[k] is the last rule at indent k
	for p.i < len(p.b) && p.b[p.i] != '[' {
		indent, m, ok := p.matchlet()
		if !ok {
			return s, false, false
		}
		if m == nil {
			// A line with unknown parts is ignored, and so are the
			// rules nested under it.
			if indent < len(stack) {
				stack = stack[:indent]
			}
			continue
		}
		if indent == 0 && string(m.value) == "__NOMAGIC__" {
			nomagic = true
			stack = stack[:0]
			continue
		}
		if indent > len(stack) {
			continue // no parent: ignored
		}
		if p.count++; p.count > maxMatchlets {
			return s, false, false
		}
		p.size = max(p.size, m.start+m.rng-1+len(m.value))
		stack = append(stack[:indent], m)
		if indent == 0 {
			s.rules = append(s.rules, m)
		} else {
			stack[indent-1].children = append(stack[indent-1].children, m)
		}
	}
	return s, nomagic, true
}

// matchlet reads "[indent]>start=value[&mask][~word-size][+range]\n".
// It returns a nil rule with ok true for a line it reads to the end but
// does not understand.
func (p *magicParser) matchlet() (indent int, m *matchlet, ok bool) {
	indent, _ = p.number(1 << 20)
	if indent >= maxIndent || !p.byte('>') {
		return 0, nil, false
	}
	m = &matchlet{rng: 1}
	if m.start, ok = p.number(maxMagicOffset); !ok || !p.byte('=') {
		return 0, nil, false
	}
	if p.i+2 > len(p.b) {
		return 0, nil, false
	}
	n := int(binary.BigEndian.Uint16(p.b[p.i:]))
	p.i += 2
	if n == 0 || p.i+n > len(p.b) {
		return 0, nil, false
	}
	m.value = p.b[p.i : p.i+n : p.i+n]
	p.i += n
	if p.byte('&') {
		if p.i+n > len(p.b) {
			return 0, nil, false
		}
		m.mask = p.b[p.i : p.i+n : p.i+n]
		p.i += n
	}
	word := 1
	if p.byte('~') {
		if word, ok = p.number(1 << 20); !ok {
			return 0, nil, false
		}
	}
	if p.byte('+') {
		if m.rng, ok = p.number(maxMagicOffset); !ok || m.rng == 0 {
			return 0, nil, false
		}
	}
	if !p.byte('\n') {
		// Unknown additions: ignore the rest of the line.
		j := bytes.IndexByte(p.b[p.i:], '\n')
		if j < 0 {
			return 0, nil, false
		}
		p.i += j + 1
		return indent, nil, true
	}
	switch word {
	case 0, 1:
	case 2, 4:
		if n%word != 0 {
			return indent, nil, true
		}
		if littleEndian {
			m.value = swapWords(m.value, word)
			if m.mask != nil {
				m.mask = swapWords(m.mask, word)
			}
		}
	default:
		return indent, nil, true
	}
	return indent, m, true
}

// swapWords returns a copy of b with each word of size w reversed:
// word-size rules give the value in big-endian order and mean the
// machine's own.
func swapWords(b []byte, w int) []byte {
	out := make([]byte, len(b))
	for i := 0; i < len(b); i += w {
		for j := range w {
			out[i+j] = b[i+w-1-j]
		}
	}
	return out
}

// matchMagic returns the type and priority of the highest-priority
// section that matches data. Among matches of that priority it prefers
// one that a glob type is a kind of.
func (db *DB) matchMagic(data []byte, globs []string) (string, int, bool) {
	if len(data) == 0 {
		return "", 0, false
	}
	budget := magicBudget
	found, pri := "", -1
	for i := range db.magic {
		s := &db.magic[i]
		if s.priority < pri || budget <= 0 {
			break
		}
		if !s.match(data, &budget) {
			continue
		}
		if found == "" {
			found, pri = s.mime, s.priority
			if len(globs) == 0 {
				break
			}
		}
		for _, g := range globs {
			if db.IsA(g, s.mime) {
				return s.mime, s.priority, true
			}
		}
	}
	return found, pri, found != ""
}

func (s *section) match(data []byte, budget *int) bool {
	for _, m := range s.rules {
		if m.match(data, budget) {
			return true
		}
	}
	return false
}

func (m *matchlet) match(data []byte, budget *int) bool {
	if !m.here(data, budget) {
		return false
	}
	if len(m.children) == 0 {
		return true
	}
	for _, c := range m.children {
		if c.match(data, budget) {
			return true
		}
	}
	return false
}

// here reports whether the rule's own value is in data.
func (m *matchlet) here(data []byte, budget *int) bool {
	n := len(m.value)
	if m.start >= len(data) || n > len(data)-m.start {
		return false
	}
	last := min(m.start+m.rng-1, len(data)-n) // last offset tried
	if m.mask == nil {
		win := data[m.start : last+n]
		*budget -= len(win)
		if *budget < 0 {
			return false
		}
		return bytes.Contains(win, m.value)
	}
	for off := m.start; off <= last; off++ {
		if *budget -= n; *budget < 0 {
			return false
		}
		ok := true
		for k := 0; k < n; k++ {
			if (data[off+k]^m.value[k])&m.mask[k] != 0 {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}
