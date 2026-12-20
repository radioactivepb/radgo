// Package ucd reads Unicode Character Database text files. It is used by
// the table generators in radlib-go, not at run time.
package ucd

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Line is one data line of a UCD file.
type Line struct {
	Lo, Hi rune     // code point range, inclusive (Lo == Hi for one code point)
	Fields []string // remaining semicolon-separated fields, trimmed
}

// Parse reads a semicolon-separated UCD file. Comments (#) and blank lines
// are skipped. The first field must be a code point or a range "X..Y".
func Parse(path string) ([]Line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Line
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for n := 1; sc.Scan(); n++ {
		s := sc.Text()
		if i := strings.IndexByte(s, '#'); i >= 0 {
			s = s[:i]
		}
		if strings.TrimSpace(s) == "" {
			continue
		}
		parts := strings.Split(s, ";")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		lo, hi, err := ParseRange(parts[0])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %v", filepath.Base(path), n, err)
		}
		out = append(out, Line{Lo: lo, Hi: hi, Fields: parts[1:]})
	}
	return out, sc.Err()
}

// ParseRange parses "XXXX" or "XXXX..YYYY".
func ParseRange(s string) (lo, hi rune, err error) {
	a, b, ok := strings.Cut(s, "..")
	l, err := strconv.ParseUint(a, 16, 32)
	if err != nil {
		return 0, 0, err
	}
	if !ok {
		return rune(l), rune(l), nil
	}
	h, err := strconv.ParseUint(b, 16, 32)
	if err != nil {
		return 0, 0, err
	}
	return rune(l), rune(h), nil
}

// ParseCodePoints parses a space-separated list of hex code points.
func ParseCodePoints(s string) ([]rune, error) {
	var out []rune
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			return nil, err
		}
		out = append(out, rune(v))
	}
	return out, nil
}

// Must panics on error; generators use it to keep code short.
func Must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// UnicodeData is one entry of UnicodeData.txt, with First/Last ranges
// expanded into Lo..Hi.
type UnicodeData struct {
	Lo, Hi    rune
	Name      string
	Category  string
	CCC       int
	Bidi      string
	Decomp    []rune
	DecompTag string // "" for canonical, else e.g. "compat", "font"
	Upper     rune   // simple uppercase mapping, or -1
	Lower     rune
	Title     rune
}

// ParseUnicodeData reads UnicodeData.txt.
func ParseUnicodeData(path string) ([]UnicodeData, error) {
	lines, err := Parse(path)
	if err != nil {
		return nil, err
	}
	var out []UnicodeData
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		f := l.Fields
		d := UnicodeData{Lo: l.Lo, Hi: l.Hi, Name: f[0], Category: f[1], Bidi: f[3]}
		d.CCC, _ = strconv.Atoi(f[2])
		if strings.HasSuffix(d.Name, ", First>") && i+1 < len(lines) {
			d.Hi = lines[i+1].Lo
			d.Name = strings.TrimSuffix(strings.TrimPrefix(d.Name, "<"), ", First>")
			i++
		}
		dm := f[4]
		if strings.HasPrefix(dm, "<") {
			j := strings.IndexByte(dm, '>')
			d.DecompTag = dm[1:j]
			dm = dm[j+1:]
		}
		if d.Decomp, err = ParseCodePoints(dm); err != nil {
			return nil, err
		}
		cp := func(s string) rune {
			if s == "" {
				return -1
			}
			v, _ := strconv.ParseUint(s, 16, 32)
			return rune(v)
		}
		d.Upper, d.Lower, d.Title = cp(f[11]), cp(f[12]), cp(f[13])
		out = append(out, d)
	}
	return out, nil
}

// Values maps each code point listed in a property file to the value in
// field 0 (for example LineBreak.txt or Scripts.txt).
func Values(path string) (map[rune]string, error) {
	lines, err := Parse(path)
	if err != nil {
		return nil, err
	}
	m := map[rune]string{}
	for _, l := range lines {
		for r := l.Lo; r <= l.Hi; r++ {
			m[r] = l.Fields[0]
		}
	}
	return m, nil
}

// Missing returns the "@missing" defaults declared in a UCD file header,
// in file order. Each entry gives a range and a value.
func Missing(path string) ([]Line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Line
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := sc.Text()
		const p = "# @missing:"
		if !strings.HasPrefix(s, p) {
			continue
		}
		parts := strings.Split(s[len(p):], ";")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		lo, hi, err := ParseRange(parts[0])
		if err != nil {
			return nil, err
		}
		out = append(out, Line{Lo: lo, Hi: hi, Fields: parts[1:]})
	}
	return out, sc.Err()
}
