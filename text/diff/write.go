package diff

import (
	"fmt"
	"strconv"
	"strings"
)

const devNull = "/dev/null"

const noNewline = "\\ No newline at end of file\n"

// validate checks the rules FilePatch.WriteTo documents.
func (f *FilePatch) validate() error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
	}
	for _, s := range []struct{ name, v string }{
		{"OldName", f.OldName}, {"NewName", f.NewName},
	} {
		if s.v == "" && (len(f.Hunks) > 0 || f.Git || f.Binary) {
			return bad("empty %s", s.name)
		}
	}
	for _, s := range []struct{ name, v string }{
		{"OldStamp", f.OldStamp}, {"NewStamp", f.NewStamp},
		{"OldHash", f.OldHash}, {"NewHash", f.NewHash},
	} {
		if strings.ContainsAny(s.v, "\n\r") {
			return bad("line break in %s", s.name)
		}
	}
	if (f.OldHash == "") != (f.NewHash == "") {
		return bad("only one of OldHash and NewHash is set")
	}
	if strings.ContainsAny(f.OldHash+f.NewHash, " .") {
		return bad("space or dot in a hash")
	}
	for _, e := range f.Extra {
		if strings.ContainsAny(e, "\n\r") || e == "" {
			return bad("empty Extra line or line break in Extra")
		}
	}
	if f.Similarity < 0 || f.Similarity > 100 || f.Dissimilarity < 0 || f.Dissimilarity > 100 {
		return bad("similarity outside 0-100")
	}
	if f.Binary && len(f.Hunks) > 0 {
		return bad("binary FilePatch with hunks")
	}
	oldEnd, newEnd := 0, 0
	for i, h := range f.Hunks {
		if h == nil {
			return bad("hunk %d is nil", i+1)
		}
		if err := h.validate(i == len(f.Hunks)-1); err != nil {
			return bad("hunk %d: %v", i+1, err)
		}
		ob, nb := h.oldBegin(), h.newBegin()
		if ob < oldEnd || nb < newEnd {
			return bad("hunk %d is out of order or overlaps the one before", i+1)
		}
		oldEnd, newEnd = ob+h.OldLines, nb+h.NewLines
	}
	return nil
}

// oldBegin returns the 0-based index of the first old line the hunk
// covers (for an empty range, the index of the line it goes before).
func (h *Hunk) oldBegin() int {
	if h.OldLines == 0 {
		return h.OldStart
	}
	return h.OldStart - 1
}

func (h *Hunk) newBegin() int {
	if h.NewLines == 0 {
		return h.NewStart
	}
	return h.NewStart - 1
}

// validate checks a hunk; its errors do not wrap ErrInvalid yet.
func (h *Hunk) validate(last bool) error {
	bad := fmt.Errorf
	if len(h.Lines) == 0 {
		return bad("no lines")
	}
	if h.OldLines < 0 || h.NewLines < 0 || h.OldStart < 0 || h.NewStart < 0 ||
		h.OldLines > 0 && h.OldStart == 0 || h.NewLines > 0 && h.NewStart == 0 {
		return bad("bad range -%d,%d +%d,%d", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
	}
	if strings.ContainsAny(h.Section, "\n\r") {
		return bad("line break in Section")
	}
	oldN, newN := 0, 0
	oldOpen, newOpen := false, false // a line without "\n" was seen on that side
	for _, l := range h.Lines {
		if l.Op > Insert {
			return bad("unknown Op %d", l.Op)
		}
		if l.Text == "" {
			return bad("empty line Text")
		}
		if i := strings.IndexByte(l.Text, '\n'); i >= 0 && i != len(l.Text)-1 {
			return bad("line break inside a line's Text")
		}
		complete := strings.HasSuffix(l.Text, "\n")
		if l.Op != Insert {
			if oldOpen {
				return bad("line after the old side's last line")
			}
			oldN++
			oldOpen = !complete
		}
		if l.Op != Delete {
			if newOpen {
				return bad("line after the new side's last line")
			}
			newN++
			newOpen = !complete
		}
		if !complete && !last {
			return bad("line without newline in a hunk that is not the last")
		}
	}
	if oldN != h.OldLines || newN != h.NewLines {
		return bad("counts -%d +%d do not match the lines (-%d +%d)", h.OldLines, h.NewLines, oldN, newN)
	}
	return nil
}

// write writes a valid f to b.
func (f *FilePatch) write(b *strings.Builder) {
	b.WriteString(f.Before)
	if f.Git && f.empty() {
		return
	}
	if f.Git {
		f.writeGitHeader(b)
	} else if len(f.Hunks) == 0 && !f.Binary {
		return
	}
	if f.Binary {
		b.WriteString("Binary files " + quoteName(f.OldName, f.Git) + " and " + quoteName(f.NewName, f.Git) + " differ\n")
		return
	}
	if len(f.Hunks) == 0 {
		return
	}
	writeName(b, "--- ", f.OldName, f.OldStamp, f.Git)
	writeName(b, "+++ ", f.NewName, f.NewStamp, f.Git)
	for _, h := range f.Hunks {
		h.write(b)
	}
}

// empty reports whether a git FilePatch changes nothing: git diff writes
// nothing for it.
func (f *FilePatch) empty() bool {
	return len(f.Hunks) == 0 && !f.Binary && !f.Created && !f.Deleted &&
		f.OldMode == f.NewMode && !f.Renamed && !f.Copied && len(f.Extra) == 0 &&
		f.Similarity == 0 && f.Dissimilarity == 0
}

func writeName(b *strings.Builder, prefix, name, stamp string, git bool) {
	b.WriteString(prefix)
	b.WriteString(quoteName(name, git))
	switch {
	case git && strings.ContainsRune(name, ' ') && !needsQuote(name, true):
		// git ends a name that contains a space with a tab.
		b.WriteByte('\t')
	case !git && stamp != "":
		b.WriteByte('\t')
		b.WriteString(stamp)
	}
	b.WriteByte('\n')
}

func (f *FilePatch) writeGitHeader(b *strings.Builder) {
	oldName, newName := f.OldName, f.NewName
	if oldName == devNull {
		oldName = sidePath(newName, "a")
	}
	if newName == devNull {
		newName = sidePath(oldName, "b")
	}
	line := quoteName(oldName, true) + " " + quoteName(newName, true)
	if o, n, ok := splitGitNames(line); !ok || o != oldName || n != newName {
		line = quoteAlways(oldName) + " " + quoteAlways(newName)
	}
	b.WriteString("diff --git " + line + "\n")
	mode := func(s string, m uint32) {
		b.WriteString(s + strconv.FormatUint(uint64(m), 8) + "\n")
	}
	indexMode := false
	switch {
	case f.Created || f.Deleted:
		if f.Created && f.NewMode != 0 {
			mode("new file mode ", f.NewMode)
		}
		if f.Deleted && f.OldMode != 0 {
			mode("deleted file mode ", f.OldMode)
		}
	case f.OldMode == f.NewMode && f.OldMode != 0 && f.OldHash != "":
		indexMode = true
	default:
		if f.OldMode != 0 {
			mode("old mode ", f.OldMode)
		}
		if f.NewMode != 0 {
			mode("new mode ", f.NewMode)
		}
	}
	if f.Similarity > 0 {
		b.WriteString("similarity index " + strconv.Itoa(f.Similarity) + "%\n")
	}
	if f.Dissimilarity > 0 {
		b.WriteString("dissimilarity index " + strconv.Itoa(f.Dissimilarity) + "%\n")
	}
	if f.Renamed {
		b.WriteString("rename from " + quoteName(stripFirst(f.OldName), true) + "\n")
		b.WriteString("rename to " + quoteName(stripFirst(f.NewName), true) + "\n")
	}
	if f.Copied {
		b.WriteString("copy from " + quoteName(stripFirst(f.OldName), true) + "\n")
		b.WriteString("copy to " + quoteName(stripFirst(f.NewName), true) + "\n")
	}
	if f.OldHash != "" {
		b.WriteString("index " + f.OldHash + ".." + f.NewHash)
		if indexMode {
			b.WriteString(" " + strconv.FormatUint(uint64(f.OldMode), 8))
		}
		b.WriteByte('\n')
	}
	for _, e := range f.Extra {
		b.WriteString(e + "\n")
	}
}

// sidePath returns name with its first path component replaced by side,
// as git names a missing file on its "diff --git" line.
func sidePath(name, side string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return side + name[i:]
	}
	return side + "/" + name
}

// stripFirst removes the first path component ("a/" or "b/").
func stripFirst(name string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func (h *Hunk) write(b *strings.Builder) {
	b.WriteString("@@ -")
	writeRange(b, h.OldStart, h.OldLines)
	b.WriteString(" +")
	writeRange(b, h.NewStart, h.NewLines)
	b.WriteString(" @@")
	if h.Section != "" {
		b.WriteString(" " + h.Section)
	}
	b.WriteByte('\n')
	for _, l := range h.Lines {
		b.WriteByte(" -+"[l.Op])
		b.WriteString(l.Text)
		if !strings.HasSuffix(l.Text, "\n") {
			b.WriteString("\n" + noNewline)
		}
	}
}

func writeRange(b *strings.Builder, start, n int) {
	b.WriteString(strconv.Itoa(start))
	if n != 1 {
		b.WriteString("," + strconv.Itoa(n))
	}
}

// needsQuote reports whether diff (git false) or git (git true) writes
// name in double quotes: when it holds a double quote, a backslash, a
// control character or a byte outside ASCII, and for diff also a space.
func needsQuote(name string, git bool) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || !git && c == ' ' {
			return true
		}
	}
	return false
}

func quoteName(name string, git bool) string {
	if name == "" || !needsQuote(name, git) {
		return name
	}
	return quoteAlways(name)
}

// quoteAlways writes name in double quotes with C-style escapes.
func quoteAlways(name string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\v':
			b.WriteString(`\v`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if c < 0x20 || c >= 0x7f {
				b.WriteByte('\\')
				b.WriteByte('0' + c>>6)
				b.WriteByte('0' + c>>3&7)
				b.WriteByte('0' + c&7)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// unquote reads a C-style quoted name at the start of s (which starts
// with '"') and returns it and the rest of s after the closing quote.
func unquote(s string) (name, rest string, ok bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return b.String(), s[i+1:], true
		case c == '\n':
			return "", "", false
		case c != '\\':
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(s) {
			return "", "", false
		}
		switch c = s[i]; c {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'v':
			b.WriteByte('\v')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case '"', '\\':
			b.WriteByte(c)
		default:
			if c < '0' || c > '3' || i+2 >= len(s) {
				return "", "", false
			}
			v := 0
			for _, d := range []byte(s[i : i+3]) {
				if d < '0' || d > '7' {
					return "", "", false
				}
				v = v*8 + int(d-'0')
			}
			b.WriteByte(byte(v))
			i += 2
		}
	}
	return "", "", false
}

// splitGitNames splits the names of a "diff --git" line (without the
// "diff --git " prefix and the line end). Unquoted names may contain
// spaces, so it prefers a split where both names are equal after their
// first path component, as git writes them, then a split before " b/".
func splitGitNames(s string) (oldName, newName string, ok bool) {
	if strings.HasPrefix(s, `"`) {
		o, rest, ok := unquote(s)
		if !ok || !strings.HasPrefix(rest, " ") {
			return "", "", false
		}
		n, ok := oneName(rest[1:])
		return o, n, ok
	}
	if i := strings.Index(s, ` "`); i >= 0 {
		if n, ok := oneName(s[i+1:]); ok {
			return s[:i], n, s[:i] != ""
		}
	}
	if len(s)%2 == 1 {
		mid := len(s) / 2
		if s[mid] == ' ' && stripFirst(s[:mid]) == stripFirst(s[mid+1:]) && s[:mid] != "" {
			return s[:mid], s[mid+1:], true
		}
	}
	if i := strings.Index(s, " b/"); i > 0 {
		return s[:i], s[i+1:], true
	}
	if i := strings.IndexByte(s, ' '); i > 0 && i < len(s)-1 {
		return s[:i], s[i+1:], true
	}
	return "", "", false
}

// oneName reads a whole string as one name, quoted or not.
func oneName(s string) (string, bool) {
	if strings.HasPrefix(s, `"`) {
		n, rest, ok := unquote(s)
		return n, ok && rest == ""
	}
	return s, s != ""
}
