package lspedit

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
)

// maxSnippetText bounds the text the snippets of one completion list
// expand to, as a short snippet can repeat a long one many times. Those
// past it are inserted as plain text.
const maxSnippetText = 4 << 20

// maxSnippetVar bounds the line or word of the text a snippet's variable
// stands for.
const maxSnippetVar = 4096

// maxSnippetTime bounds the time spent on that, on the UI goroutine: a
// snippet can also take many steps to make little text, or none. A var
// so that the test does not depend on how fast the machine is.
var maxSnippetTime = 200 * time.Millisecond

// widgetSnippet is s as CodeEditor takes it.
func widgetSnippet(s lsp.Snippet) *widget.Snippet {
	out := &widget.Snippet{Text: s.Text, Stops: make([]widget.SnippetStop, len(s.Stops))}
	for i, t := range s.Stops {
		st := widget.SnippetStop{Choices: t.Choices, Ranges: make([]widget.SnippetRange, len(t.Ranges))}
		for k, r := range t.Ranges {
			st.Ranges[k] = widget.SnippetRange{Start: r.Start, End: r.End}
		}
		out.Stops[i] = st
	}
	return out
}

// snippetVars gives the values of a snippet's variables for a completion
// at off: the file's names, the line and word there, and the date. There
// is no selection when completing, and the clipboard is not read. A name it
// does not know becomes a tab stop, as the protocol says.
func (b *Binding) snippetVars(off int) func(name string) (string, bool) {
	snap := b.ed.Buffer().Snapshot()
	line := snap.LineOf(off)
	ls, le := snap.LineStart(line), snap.LineEnd(line)
	// Only text here, so the app's own file may be on a share too.
	path, err := b.uri.Path()
	if err != nil {
		path = ""
	}
	base, dir := "", ""
	if path != "" {
		base, dir = filepath.Base(path), filepath.Dir(path)
	}
	root := ""
	if b.ws != nil {
		root = b.ws.root
	}
	now := time.Now()
	return func(name string) (string, bool) {
		switch name {
		case "TM_SELECTED_TEXT", "CLIPBOARD":
			return "", true
		case "TM_CURRENT_LINE":
			return varText(snap, ls, le), true
		case "TM_CURRENT_WORD":
			s, e := snap.WordAt(off)
			return varText(snap, s, e), true
		case "TM_LINE_INDEX":
			return strconv.Itoa(line), true
		case "TM_LINE_NUMBER":
			return strconv.Itoa(line + 1), true
		case "TM_FILENAME":
			return base, true
		case "TM_FILENAME_BASE":
			return strings.TrimSuffix(base, filepath.Ext(base)), true
		case "TM_DIRECTORY":
			return dir, true
		case "TM_FILEPATH":
			return path, true
		case "RELATIVE_FILEPATH":
			if rel, err := filepath.Rel(root, path); root != "" && err == nil && filepath.IsLocal(rel) {
				return rel, true
			}
			return base, true
		case "WORKSPACE_FOLDER":
			return root, true
		case "WORKSPACE_NAME":
			if root == "" {
				return "", true
			}
			return filepath.Base(root), true
		case "CURRENT_YEAR":
			return now.Format("2006"), true
		case "CURRENT_YEAR_SHORT":
			return now.Format("06"), true
		case "CURRENT_MONTH":
			return now.Format("01"), true
		case "CURRENT_MONTH_NAME":
			return now.Format("January"), true
		case "CURRENT_MONTH_NAME_SHORT":
			return now.Format("Jan"), true
		case "CURRENT_DATE":
			return now.Format("02"), true
		case "CURRENT_DAY_NAME":
			return now.Format("Monday"), true
		case "CURRENT_DAY_NAME_SHORT":
			return now.Format("Mon"), true
		case "CURRENT_HOUR":
			return now.Format("15"), true
		case "CURRENT_MINUTE":
			return now.Format("04"), true
		case "CURRENT_SECOND":
			return now.Format("05"), true
		case "CURRENT_SECONDS_UNIX":
			return strconv.FormatInt(now.Unix(), 10), true
		case "CURRENT_TIMEZONE_OFFSET":
			return now.Format("-07:00"), true
		case "RANDOM":
			return fmt.Sprintf("%06d", binary.BigEndian.Uint32(random(4))%1_000_000), true
		case "RANDOM_HEX":
			return hex.EncodeToString(random(3)), true
		case "UUID":
			u := random(16)
			u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
			return fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:]), true
		}
		return "", false
	}
}

// varText returns the text of [start, end) for a snippet's variable, cut
// at the start of a character when it is longer than maxSnippetVar bytes.
func varText(snap buffer.Snapshot, start, end int) string {
	if end-start <= maxSnippetVar {
		return string(snap.Slice(start, end))
	}
	s := snap.Slice(start, start+maxSnippetVar+1)
	n := maxSnippetVar
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return string(s[:n])
}

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails
	return b
}
