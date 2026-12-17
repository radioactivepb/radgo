package hyphen

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseTeX reads TeX hyphenation patterns: a \patterns{...} group and an
// optional \hyphenation{...} group of exceptions ("as-so-ciate"), as in
// the hyph-utf8 files of TeX Live (hyph-en-us.tex and so on). The
// letter minimums come from the file's "hyphenmins" header when it has
// one, else TeX's defaults (2 and 3).
func ParseTeX(data []byte) (*Dict, error) {
	text := string(data)
	left, right := texHyphenmins(text)
	text = stripTeXComments(text)
	if !strings.Contains(text, `\patterns`) {
		return nil, ErrBadDictionary
	}
	pats := texGroup(text, `\patterns`)
	exc := texGroup(text, `\hyphenation`)
	return ParsePatterns(pats, exc, left, right)
}

// ParsePatterns builds a dictionary from Liang patterns ("a1b", ".ab4c")
// and exceptions ("hy-phen-ation"), each separated by white space, as in
// the .pat.txt and .hyp.txt files of hyph-utf8, with the given letter
// minimums (0 means 2). Unlike libhyphen dictionaries, the patterns need
// no preprocessing: every matching pattern counts, as in TeX. With no
// patterns, only the exceptions hyphenate (hyph-ar.tex and others have
// an empty \patterns group: those languages are not hyphenated).
func ParsePatterns(patterns, exceptions string, left, right int) (*Dict, error) {
	type pat struct {
		letters string
		digits  []byte
	}
	byLetters := map[string]int{}
	var list []pat
	for _, tok := range strings.Fields(patterns) {
		// Lower each letter before counting its bytes: a letter whose
		// lowercase has another UTF-8 length (U+212A KELVIN SIGN is
		// "k") would otherwise leave digits out of step (#401).
		var letters []byte
		digits := []byte{'0'}
		for _, r := range tok {
			if r >= '0' && r <= '9' {
				digits[len(digits)-1] = byte(r)
				continue
			}
			n := len(letters)
			letters = utf8.AppendRune(letters, unicode.ToLower(r))
			for range len(letters) - n {
				digits = append(digits, '0')
			}
		}
		l := string(letters)
		if l == "" {
			continue
		}
		if k, ok := byLetters[l]; ok {
			list[k].digits = digits
			continue
		}
		byLetters[l] = len(list)
		list = append(list, pat{l, digits})
	}
	// libhyphen's automaton applies only the match of its current
	// state: the longest pattern prefix that ends the text read so far.
	// So, as libhyphen's substrings.pl does for LibreOffice's files,
	// give every pattern prefix that ends with one or more patterns the
	// combined values of all of them.
	type prefix struct {
		letters string
		digits  []byte
	}
	byPrefix := map[string]int{}
	var prefixes []prefix
	long := 0
	for _, p := range list {
		// A prefix line of more than maxChars-2 letters is longer than
		// the loader accepts and would be skipped, so do not build it:
		// that work is quadratic in the pattern's length (#261).
		end := len(p.letters)
		if end > maxChars-2 {
			end = maxChars - 2
			long++
		}
		for e := 1; e <= end; e++ {
			k := -1
			for a := 0; a < e; a++ {
				sub, ok := byLetters[p.letters[a:e]]
				if !ok {
					continue
				}
				if k < 0 {
					var seen bool
					if k, seen = byPrefix[p.letters[:e]]; !seen {
						k = len(prefixes)
						byPrefix[p.letters[:e]] = k
						prefixes = append(prefixes, prefix{p.letters[:e], bytes.Repeat([]byte{'0'}, e+1)})
					}
				}
				m := prefixes[k].digits
				for t, dg := range list[sub].digits {
					m[a+t] = max(m[a+t], dg)
				}
			}
		}
	}
	var sb strings.Builder
	sb.WriteString("UTF-8\n")
	if left > 0 {
		sb.WriteString("LEFTHYPHENMIN " + strconv.Itoa(left) + "\n")
	}
	if right > 0 {
		sb.WriteString("RIGHTHYPHENMIN " + strconv.Itoa(right) + "\n")
	}
	for _, p := range prefixes {
		for k := 0; k <= len(p.letters); k++ {
			if p.digits[k] != '0' {
				sb.WriteByte(p.digits[k])
			}
			if k < len(p.letters) {
				sb.WriteByte(p.letters[k])
			}
		}
		sb.WriteByte('\n')
	}
	d, err := parse([]byte(sb.String()), true)
	if err != nil {
		return nil, err
	}
	for ; long > 0 && len(d.warnings) < 100; long-- {
		d.warnings = append(d.warnings, "skipped a pattern line longer than 98 bytes")
	}
	for _, tok := range strings.Fields(exceptions) {
		var word []rune
		var pts []int
		for _, r := range tok {
			if r == '-' {
				pts = append(pts, len(word))
				continue
			}
			word = append(word, unicode.ToLower(r))
		}
		if len(word) == 0 {
			continue
		}
		if d.exc == nil {
			d.exc = map[string][]int{}
		}
		var clean []int
		for _, p := range pts {
			if p > 0 && p < len(word) && (len(clean) == 0 || clean[len(clean)-1] != p) {
				clean = append(clean, p)
			}
		}
		d.exc[string(word)] = clean
	}
	return d, nil
}

// texHyphenmins reads the "hyphenmins: typesetting: left/right" header
// of hyph-utf8 files.
func texHyphenmins(text string) (left, right int) {
	left, right = 2, 3
	i := strings.Index(text, "hyphenmins:")
	if i < 0 {
		return
	}
	section := ""
	for _, line := range strings.Split(text[i:], "\n")[1:] {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "%"))
		if !strings.HasPrefix(line, "left:") && !strings.HasPrefix(line, "right:") {
			if strings.HasSuffix(line, ":") {
				section = line
				continue
			}
			break
		}
		if section != "typesetting:" {
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			continue
		}
		if k == "left" {
			left = n
		} else {
			right = n
		}
	}
	return
}

func stripTeXComments(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		for j := 0; j < len(l); j++ {
			if l[j] == '%' && (j == 0 || l[j-1] != '\\') {
				l = l[:j]
				break
			}
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

// texGroup returns the contents of every name{...} group.
func texGroup(text, name string) string {
	var out strings.Builder
	for {
		i := strings.Index(text, name)
		if i < 0 {
			return out.String()
		}
		text = text[i+len(name):]
		j := strings.IndexByte(text, '{')
		if j < 0 || strings.TrimSpace(text[:j]) != "" {
			continue
		}
		text = text[j+1:]
		k := strings.IndexByte(text, '}')
		if k < 0 {
			k = len(text)
		}
		out.WriteString(text[:k])
		out.WriteByte('\n')
		text = text[k:]
	}
}
