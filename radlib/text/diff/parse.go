package diff

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// parser reads a patch line by line. Lines keep their line ends.
type parser struct {
	lines  []string
	i      int // next line
	keepCR bool
	cr     bool // strip one "\r" before "\n" in the current file section
}

func (p *parser) errorf(line int, format string, args ...any) error {
	return &SyntaxError{Line: line + 1, Msg: fmt.Sprintf(format, args...)}
}

// line returns line i with the current file's carriage returns removed.
func (p *parser) line(i int) string {
	l := p.lines[i]
	if p.cr && strings.HasSuffix(l, "\r\n") {
		l = l[:len(l)-2] + "\n"
	}
	return l
}

// startCR decides whether the file section whose header is line i has
// its carriage returns stripped.
func (p *parser) startCR(i int) {
	p.cr = !p.keepCR && strings.HasSuffix(p.lines[i], "\r\n")
}

func (p *parser) parse() (*Patch, error) {
	p.unindent()
	patch := &Patch{}
	var pending strings.Builder
	flush := func() string {
		s := pending.String()
		pending.Reset()
		return s
	}
	add := func(f *FilePatch, before string) {
		if len(patch.Files) == 0 {
			patch.Preamble = before
		} else {
			f.Before = before
		}
		patch.Files = append(patch.Files, f)
	}
	for p.i < len(p.lines) {
		l := p.lines[p.i]
		switch {
		case strings.HasPrefix(l, "diff --git "):
			before := flush()
			f, err := p.gitFile()
			if err != nil {
				return nil, err
			}
			add(f, before)
		case p.isPlainHeader(p.i):
			before := flush()
			f, err := p.plainFile()
			if err != nil {
				return nil, err
			}
			add(f, before)
		case isBinaryLine(l) && binaryOK(trimEOL(l)):
			before := flush()
			f := &FilePatch{Binary: true}
			f.OldName, f.NewName = binaryNames(trimEOL(l))
			p.i++
			add(f, before)
		case strings.HasPrefix(l, "*** ") && p.i+1 < len(p.lines) && strings.HasPrefix(p.lines[p.i+1], "--- "):
			return nil, fmt.Errorf("%w: context diff at line %d", ErrUnsupported, p.i+1)
		default:
			pending.WriteString(l)
			p.i++
		}
	}
	rest := flush()
	if len(patch.Files) > 0 {
		patch.Trailer = rest
	} else {
		patch.Preamble = rest
		for i, l := range p.lines {
			if isNormalCommand(trimEOL(l)) {
				return nil, fmt.Errorf("%w: normal or ed diff at line %d", ErrUnsupported, i+1)
			}
		}
	}
	return patch, nil
}

// unindent removes the indent of the first file header from every line
// that starts with it, for patches pasted with an indent.
func (p *parser) unindent() {
	indent := ""
	for i, l := range p.lines {
		t := strings.TrimLeft(l, " \t")
		if len(t) == len(l) {
			if strings.HasPrefix(l, "diff --git ") || p.isPlainHeader(i) {
				return
			}
			continue
		}
		in := l[:len(l)-len(t)]
		if strings.HasPrefix(t, "diff --git ") ||
			strings.HasPrefix(t, "--- ") && i+2 < len(p.lines) &&
				strings.HasPrefix(p.lines[i+1], in+"+++ ") && strings.HasPrefix(p.lines[i+2], in+"@@ -") {
			indent = in
			break
		}
	}
	if indent == "" {
		return
	}
	for i, l := range p.lines {
		p.lines[i] = strings.TrimPrefix(l, indent)
	}
}

// isPlainHeader reports whether line i starts a "---", "+++", "@@" file.
func (p *parser) isPlainHeader(i int) bool {
	return i+2 < len(p.lines) && strings.HasPrefix(p.lines[i], "--- ") &&
		strings.HasPrefix(p.lines[i+1], "+++ ") && strings.HasPrefix(p.lines[i+2], "@@ -")
}

func trimEOL(l string) string {
	l = strings.TrimSuffix(l, "\n")
	return strings.TrimSuffix(l, "\r")
}

func isBinaryLine(l string) bool {
	l = trimEOL(l)
	return strings.HasPrefix(l, "Binary files ") && strings.HasSuffix(l, " differ")
}

// binaryNames reads "Binary files X and Y differ".
func binaryNames(l string) (string, string) {
	s := strings.TrimSuffix(strings.TrimPrefix(l, "Binary files "), " differ")
	if strings.HasPrefix(s, `"`) {
		if o, rest, ok := unquote(s); ok && strings.HasPrefix(rest, " and ") {
			if n, ok := oneName(rest[5:]); ok {
				return o, n
			}
		}
	}
	if i := strings.Index(s, ` and "`); i >= 0 {
		if n, ok := oneName(s[i+5:]); ok {
			return s[:i], n
		}
	}
	if i := strings.Index(s, " and "); i >= 0 {
		return s[:i], s[i+5:]
	}
	return s, s
}

// binaryOK reports whether a "Binary files" line names two files.
func binaryOK(l string) bool {
	o, n := binaryNames(l)
	return o != "" && n != ""
}

// isNormalCommand reports whether l looks like a normal diff or ed
// command line such as "3c3" or "5,7d4".
func isNormalCommand(l string) bool {
	num := func(s string) string {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return ""
		}
		s2 := s[i:]
		if strings.HasPrefix(s2, ",") {
			j := 1
			for j < len(s2) && s2[j] >= '0' && s2[j] <= '9' {
				j++
			}
			if j == 1 {
				return ""
			}
			s2 = s2[j:]
		}
		return "x" + s2
	}
	r := num(l)
	if r == "" || len(r) < 2 || !strings.ContainsRune("acd", rune(r[1])) {
		return false
	}
	rest := r[2:]
	if rest == "" {
		return r[1] != 'c' // ed: "5a", "3d"
	}
	return num(rest) == "x"
}

// header reads a "--- " or "+++ " line: the name, quoted or not, and the
// stamp after a tab.
func (p *parser) header(i int, prefix string) (name, stamp string, err error) {
	l := trimEOL(p.line(i))[len(prefix):]
	if strings.HasPrefix(l, `"`) {
		n, rest, ok := unquote(l)
		if !ok {
			return "", "", p.errorf(i, "bad quoted name")
		}
		if rest != "" && !strings.HasPrefix(rest, "\t") {
			return "", "", p.errorf(i, "text after quoted name")
		}
		if rest != "" {
			stamp = rest[1:]
		}
		name = n
	} else if j := strings.IndexByte(l, '\t'); j >= 0 {
		name, stamp = l[:j], l[j+1:]
	} else {
		name = l
	}
	if name == "" {
		return "", "", p.errorf(i, "empty file name")
	}
	return name, stamp, nil
}

// plainFile reads a file that starts with "---", "+++" and a hunk.
func (p *parser) plainFile() (*FilePatch, error) {
	f := &FilePatch{}
	start := p.i
	p.startCR(p.i)
	if err := p.names(f); err != nil {
		return nil, err
	}
	if err := p.hunks(f); err != nil {
		return nil, err
	}
	f.Created = f.OldName == devNull || epochEmpty(f.OldStamp, f, true)
	f.Deleted = f.NewName == devNull || epochEmpty(f.NewStamp, f, false)
	if f.Created && f.Deleted {
		f.Created, f.Deleted = f.OldName == devNull, f.NewName == devNull
	}
	return f, p.check(f, start)
}

// names reads the "---" and "+++" lines at p.i.
func (p *parser) names(f *FilePatch) error {
	var err error
	if f.OldName, f.OldStamp, err = p.header(p.i, "--- "); err != nil {
		return err
	}
	if f.NewName, f.NewStamp, err = p.header(p.i+1, "+++ "); err != nil {
		return err
	}
	p.i += 2
	return nil
}

// check validates a parsed file and reports a problem at its header.
func (p *parser) check(f *FilePatch, start int) error {
	if err := f.validate(); err != nil {
		msg := strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
		return p.errorf(start, "%s", msg)
	}
	return nil
}

// epochEmpty reports whether stamp is the Unix epoch and every hunk has
// an empty range on that side: diff -N's way of writing a missing file.
func epochEmpty(stamp string, f *FilePatch, old bool) bool {
	t, err := ParseTimestamp(stamp)
	if err != nil || t.Unix() != 0 || t.Nanosecond() != 0 || len(f.Hunks) == 0 {
		return false
	}
	for _, h := range f.Hunks {
		if old && h.OldLines != 0 || !old && h.NewLines != 0 {
			return false
		}
	}
	return true
}

// hunks reads the hunks at p.i.
func (p *parser) hunks(f *FilePatch) error {
	for p.i < len(p.lines) && strings.HasPrefix(p.line(p.i), "@@ -") {
		h, err := p.hunk()
		if err != nil {
			return err
		}
		f.Hunks = append(f.Hunks, h)
	}
	return nil
}

func (p *parser) hunk() (*Hunk, error) {
	at := p.i
	l := trimEOL(p.line(p.i))
	h := &Hunk{}
	rest := l[len("@@ -"):]
	var err error
	if h.OldStart, h.OldLines, rest, err = parseRange(rest); err != nil {
		return nil, p.errorf(at, "%v", err)
	}
	if !strings.HasPrefix(rest, " +") {
		return nil, p.errorf(at, "bad hunk header")
	}
	if h.NewStart, h.NewLines, rest, err = parseRange(rest[2:]); err != nil {
		return nil, p.errorf(at, "%v", err)
	}
	switch {
	case rest == " @@":
	case strings.HasPrefix(rest, " @@ "):
		h.Section = rest[4:]
	case strings.HasPrefix(rest, " @@"):
		h.Section = rest[3:] // tolerated: section text without a space
		if strings.HasPrefix(h.Section, " ") {
			h.Section = h.Section[1:]
		}
	default:
		return nil, p.errorf(at, "bad hunk header")
	}
	p.i++
	oldLeft, newLeft := h.OldLines, h.NewLines
	for oldLeft > 0 || newLeft > 0 {
		if p.i >= len(p.lines) {
			return nil, p.errorf(p.i-1, "patch ends inside a hunk")
		}
		l := p.line(p.i)
		if !strings.HasSuffix(l, "\n") {
			l += "\n" // a patch file without a final newline
		}
		var op Op
		var text string
		switch l[0] {
		case ' ':
			op, text = Equal, l[1:]
		case '-':
			op, text = Delete, l[1:]
		case '+':
			op, text = Insert, l[1:]
		case '\n':
			op, text = Equal, "\n" // context line that lost its space
		case '\r':
			if l != "\r\n" {
				return nil, p.errorf(p.i, "unexpected line in hunk")
			}
			op, text = Equal, l
		case '\\':
			if err := p.noNewline(h); err != nil {
				return nil, err
			}
			continue
		default:
			return nil, p.errorf(p.i, "unexpected line in hunk")
		}
		if op != Insert {
			if oldLeft == 0 {
				return nil, p.errorf(p.i, "more old lines than the hunk header says")
			}
			oldLeft--
		}
		if op != Delete {
			if newLeft == 0 {
				return nil, p.errorf(p.i, "more new lines than the hunk header says")
			}
			newLeft--
		}
		h.Lines = append(h.Lines, Line{op, text})
		p.i++
	}
	if p.i < len(p.lines) && strings.HasPrefix(p.lines[p.i], `\`) {
		if err := p.noNewline(h); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// noNewline handles a "\ No newline at end of file" line at p.i.
func (p *parser) noNewline(h *Hunk) error {
	if len(h.Lines) == 0 {
		return p.errorf(p.i, `"\" line before any hunk line`)
	}
	last := &h.Lines[len(h.Lines)-1]
	if !strings.HasSuffix(last.Text, "\n") {
		return p.errorf(p.i, `repeated "\" line`)
	}
	last.Text = last.Text[:len(last.Text)-1]
	if last.Text == "" {
		return p.errorf(p.i, `"\" line after an empty line`)
	}
	p.i++
	return nil
}

var errRange = errors.New("bad line range in hunk header")

// parseRange reads "start[,count]" at the start of s.
func parseRange(s string) (start, n int, rest string, err error) {
	num := func(s string) (int, string, error) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, "", errRange
		}
		v, err := strconv.Atoi(s[:i])
		if err != nil || v > 1<<30 {
			return 0, "", errors.New("line number too large in hunk header")
		}
		return v, s[i:], nil
	}
	if start, s, err = num(s); err != nil {
		return
	}
	n = 1
	if strings.HasPrefix(s, ",") {
		if n, s, err = num(s[1:]); err != nil {
			return
		}
	}
	return start, n, s, nil
}

// gitFile reads a file that starts with a "diff --git" line.
func (p *parser) gitFile() (*FilePatch, error) {
	start := p.i
	p.startCR(p.i)
	f := &FilePatch{Git: true}
	names := trimEOL(p.line(p.i))[len("diff --git "):]
	var ok bool
	if f.OldName, f.NewName, ok = splitGitNames(names); !ok {
		return nil, p.errorf(p.i, "bad names on diff --git line")
	}
	p.i++
	indexMode := uint32(0)
	hasNames := false // names came from "---" and "+++" lines
header:
	for p.i < len(p.lines) {
		l := trimEOL(p.line(p.i))
		key, val, known := gitKey(l)
		switch {
		case known:
			if err := p.gitHeaderLine(f, key, val, &indexMode); err != nil {
				return nil, err
			}
			p.i++
		case p.isPlainHeader(p.i):
			if err := p.names(f); err != nil {
				return nil, err
			}
			hasNames = true
			if err := p.hunks(f); err != nil {
				return nil, err
			}
			break header
		case strings.HasPrefix(l, "@@ -"):
			if err := p.hunks(f); err != nil {
				return nil, err
			}
			break header
		case isBinaryLine(l):
			f.Binary = true
			p.i++
			break header
		case l == "GIT binary patch":
			f.Binary = true
			p.i++
			p.skipBinary()
			break header
		case p.extraLine(p.i):
			f.Extra = append(f.Extra, l)
			p.i++
		default:
			break header
		}
	}
	if !f.Created && !f.Deleted && indexMode != 0 && f.OldMode == 0 && f.NewMode == 0 {
		f.OldMode, f.NewMode = indexMode, indexMode
	}
	if f.OldName == devNull || f.NewName == devNull {
		if !hasNames {
			return nil, p.errorf(start, "/dev/null on the diff --git line")
		}
		f.Created = f.Created || f.OldName == devNull
		f.Deleted = f.Deleted || f.NewName == devNull
	}
	if f.Created && f.Deleted || f.Created && f.OldMode != 0 || f.Deleted && f.NewMode != 0 {
		return nil, p.errorf(start, "conflicting file mode lines")
	}
	return f, p.check(f, start)
}

var gitKeys = []string{
	"old mode ", "new mode ", "deleted file mode ", "new file mode ",
	"similarity index ", "dissimilarity index ", "rename from ", "rename to ",
	"copy from ", "copy to ", "rename old ", "rename new ", "index ",
}

func gitKey(l string) (key, val string, ok bool) {
	for _, k := range gitKeys {
		if strings.HasPrefix(l, k) {
			return k, l[len(k):], true
		}
	}
	return "", "", false
}

func (p *parser) gitHeaderLine(f *FilePatch, key, val string, indexMode *uint32) error {
	mode := func() (uint32, error) {
		m, err := strconv.ParseUint(val, 8, 32)
		if err != nil || m == 0 {
			return 0, p.errorf(p.i, "bad file mode %q", val)
		}
		return uint32(m), nil
	}
	pct := func() (int, error) {
		v, err := strconv.Atoi(strings.TrimSuffix(val, "%"))
		if err != nil || v < 0 || v > 100 || !strings.HasSuffix(val, "%") {
			return 0, p.errorf(p.i, "bad percentage %q", val)
		}
		return v, nil
	}
	var err error
	switch key {
	case "old mode ":
		f.OldMode, err = mode()
	case "new mode ":
		f.NewMode, err = mode()
	case "deleted file mode ":
		f.Deleted = true
		f.OldMode, err = mode()
	case "new file mode ":
		f.Created = true
		f.NewMode, err = mode()
	case "similarity index ":
		f.Similarity, err = pct()
	case "dissimilarity index ":
		f.Dissimilarity, err = pct()
	case "rename from ", "rename to ", "rename old ", "rename new ":
		f.Renamed = true
	case "copy from ", "copy to ":
		f.Copied = true
	case "index ":
		hashes, m, hasMode := strings.Cut(val, " ")
		o, n, ok := strings.Cut(hashes, "..")
		if !ok || !isHex(o) || !isHex(n) {
			return p.errorf(p.i, "bad index line")
		}
		f.OldHash, f.NewHash = o, n
		if hasMode {
			val = m
			*indexMode, err = mode()
		}
	}
	return err
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// extraLine reports whether line i is an unknown git extended header
// line: one that does not look like patch text and is followed, past
// other header lines, by the start of the file's changes.
func (p *parser) extraLine(i int) bool {
	for j := i; j < len(p.lines); j++ {
		l := trimEOL(p.line(j))
		if _, _, known := gitKey(l); known {
			continue
		}
		if p.isPlainHeader(j) || strings.HasPrefix(l, "@@ -") || isBinaryLine(l) || l == "GIT binary patch" {
			return j > i
		}
		if l == "" || strings.HasPrefix(l, "diff ") || strings.ContainsAny(l[:1], " -+@\\") {
			return false
		}
	}
	return false
}

// skipBinary skips the data of a "GIT binary patch" section.
func (p *parser) skipBinary() {
	for p.i < len(p.lines) {
		l := trimEOL(p.line(p.i))
		if l == "" || strings.HasPrefix(l, "literal ") || strings.HasPrefix(l, "delta ") || isBase85Line(l) {
			p.i++
			continue
		}
		return
	}
}

// isBase85Line reports whether l looks like a line of git's base-85
// binary data: a length letter, then base-85 characters.
func isBase85Line(l string) bool {
	if len(l) < 6 {
		return false
	}
	c := l[0]
	if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
		return false
	}
	for i := 1; i < len(l); i++ {
		c := l[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte("!#$%&()*+-;<=>?@^_`{|}~", c) >= 0) {
			return false
		}
	}
	return true
}
