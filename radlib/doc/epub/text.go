package epub

import (
	"encoding/xml"
	"fmt"
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Text returns the readable text of an XHTML (or HTML-like) content
// document: paragraphs, headings and list items on their own lines,
// table cells separated by tabs, preformatted text kept as is, and
// head, script, style and ruby annotations left out. Images show
// their alt text in brackets. A document that costs far more to read
// than the file's size (see Options.MaxItemSize) gives the text read so
// far and ErrTooLarge.
func (it *Item) Text() (string, error) {
	return it.text(&xmlCount{limit: it.book.nodes})
}

// text is Text with the document counted into count.
func (it *Item) text(count *xmlCount) (string, error) {
	data, err := it.Read()
	if err != nil {
		return "", err
	}
	return xhtmlText(data, count)
}

// Text returns the text of the book's linear spine items in reading
// order, each followed by a blank line; see Item.Text. An item that the
// spine lists more than once is emitted once, at its first position.
//
// The items together have the limits one has: past Options.MaxItemSize
// bytes beyond 256 times their compressed sizes, or the XML elements a file
// of this size may hold, Text returns the text read so far and
// ErrTooLarge.
func (b *Book) Text() (string, error) {
	var sb strings.Builder
	left := b.opt.MaxItemSize // past freely compressed bytes
	count := &xmlCount{limit: b.nodes}
	seen := map[*Item]bool{} // a spine may repeat one item; emit it once
	for _, it := range b.Spine {
		if !it.Linear || !isContent(it.MediaType) || seen[it] {
			continue
		}
		seen[it] = true
		if f := b.file(it.Path); f != nil {
			// An item over its own limit fails when read.
			n := min(opc.XMLInflation(f), b.opt.MaxItemSize)
			if n > left {
				return sb.String(), fmt.Errorf("%w: the items decompress past %d bytes", ErrTooLarge, b.opt.MaxItemSize)
			}
			left -= n
		}
		// A document past a limit still gives the text before it.
		t, err := it.text(count)
		if t = strings.TrimSpace(t); t != "" {
			sb.WriteString(t)
			sb.WriteString("\n\n")
		}
		if err != nil {
			return sb.String(), err
		}
	}
	return sb.String(), nil
}

func isContent(mt string) bool {
	return mt == "application/xhtml+xml" || mt == "text/html" || mt == "application/x-dtbook+xml"
}

var blockTags = map[string]bool{
	"p": true, "div": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"li": true, "dt": true, "dd": true, "blockquote": true, "section": true, "article": true,
	"aside": true, "header": true, "footer": true, "nav": true, "figure": true, "figcaption": true,
	"tr": true, "table": true, "ul": true, "ol": true, "dl": true, "hr": true, "address": true,
	"caption": true, "body": true, "main": true, "pre": true,
}

var skipTags = map[string]bool{"head": true, "script": true, "style": true, "rt": true, "rp": true, "template": true}

// maxTokens is the tags and runs of text one content document may hold. A
// variable so tests can reach it quickly.
var maxTokens = 1 << 24

// xhtmlText returns the text of a content document. It returns an error
// only for one past a limit, with the text before it.
func xhtmlText(data []byte, count *xmlCount) (string, error) {
	d := newDecoder(data)
	d.AutoClose = xml.HTMLAutoClose
	var fail error
	var out strings.Builder
	var line strings.Builder // current paragraph, whitespace collapsed
	skip, pre := 0, 0
	space := false
	flush := func() {
		s := strings.TrimSpace(line.String())
		if s != "" {
			out.WriteString(s)
			out.WriteByte('\n')
		}
		line.Reset()
		space = false
	}
	for n := 0; ; n++ {
		tok, err := d.Token()
		if err != nil {
			fail = textError(err)
			break
		}
		if n == maxTokens && count.limit != math.MaxInt {
			fail = fmt.Errorf("%w: a document of more than %d tags and texts", ErrTooLarge, maxTokens)
			break
		}
		if count.limit != math.MaxInt && !count.add(tok) {
			fail = errTooManyNodes
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if skipTags[name] {
				skip++
				continue
			}
			if skip > 0 {
				continue
			}
			switch {
			case name == "br":
				if pre > 0 {
					line.WriteByte('\n')
				} else {
					flush()
				}
			case name == "td" || name == "th":
				if line.Len() > 0 {
					line.WriteByte('\t')
					space = false
				}
			case name == "img":
				for _, a := range t.Attr {
					if a.Name.Local == "alt" && strings.TrimSpace(a.Value) != "" {
						if space && line.Len() > 0 {
							line.WriteByte(' ')
						}
						line.WriteString("[" + strings.TrimSpace(a.Value) + "]")
						space = false
					}
				}
			case blockTags[name]:
				flush()
				if name == "pre" {
					pre++
				}
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if skipTags[name] {
				if skip > 0 {
					skip--
				}
				continue
			}
			if skip > 0 {
				continue
			}
			if blockTags[name] {
				if name == "pre" && pre > 0 {
					s := strings.Trim(line.String(), "\n")
					if s != "" {
						out.WriteString(s + "\n")
					}
					line.Reset()
					pre--
					continue
				}
				flush()
			}
		case xml.CharData:
			if skip > 0 {
				continue
			}
			if pre > 0 {
				line.Write(t)
				continue
			}
			for _, r := range string(t) {
				if isSpace(r) {
					space = true
					continue
				}
				if space && line.Len() > 0 {
					line.WriteByte(' ')
				}
				space = false
				line.WriteRune(r)
			}
		}
	}
	flush()
	return out.String(), fail
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }
