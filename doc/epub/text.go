package epub

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
)

// Text returns the readable text of an XHTML (or HTML-like) content
// document: paragraphs, headings and list items on their own lines,
// table cells separated by tabs, preformatted text kept as is, and
// head, script, style and ruby annotations left out. Images show
// their alt text in brackets.
func (it *Item) Text() (string, error) {
	data, err := it.Read()
	if err != nil {
		return "", err
	}
	return xhtmlText(data), nil
}

// Text returns the text of the book's linear spine items in reading
// order, each followed by a blank line; see Item.Text. An item that the
// spine lists more than once is emitted once, at its first position.
func (b *Book) Text() (string, error) {
	var sb strings.Builder
	seen := map[*Item]bool{} // a spine may repeat one item; emit it once
	for _, it := range b.Spine {
		if !it.Linear || !isContent(it.MediaType) || seen[it] {
			continue
		}
		seen[it] = true
		t, err := it.Text()
		if err != nil {
			return sb.String(), err
		}
		if t = strings.TrimSpace(t); t != "" {
			sb.WriteString(t)
			sb.WriteString("\n\n")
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

func xhtmlText(data []byte) string {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader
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
	for n := 0; n < 1<<24; n++ {
		tok, err := d.Token()
		if err == io.EOF || err != nil {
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
	return out.String()
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }
