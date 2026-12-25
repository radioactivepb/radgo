package webdav

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// NS is the WebDAV XML namespace, "DAV:".
const NS = davxml.NSDAV

// limits are the effective Options limits; a negative value means none.
type limits struct {
	body      int64
	responses int
	prop      int
	depth     int
}

// countReader fails with ErrTooLarge once more than n bytes were read.
type countReader struct {
	r io.Reader
	n int64 // bytes left; negative: no limit
}

func (c *countReader) Read(p []byte) (int, error) {
	if c.n < 0 {
		return c.r.Read(p)
	}
	if c.n == 0 {
		// Allow reading exactly the limit: only fail if more data exists.
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: body over the size limit", ErrTooLarge)
		}
		return 0, err
	}
	if int64(len(p)) > c.n {
		p = p[:c.n]
	}
	n, err := c.r.Read(p)
	c.n -= int64(n)
	return n, err
}

// tokens wraps an xml.Decoder with a depth limit.
type tokens struct {
	d     *xml.Decoder
	depth int
	max   int
}

func newTokens(r io.Reader, lim *limits) *tokens {
	br := bufio.NewReader(&countReader{r: r, n: lim.body})
	// encoding/xml does not skip a UTF-8 byte order mark.
	if b, err := br.Peek(3); err == nil && bytes.Equal(b, []byte{0xEF, 0xBB, 0xBF}) {
		br.Discard(3)
	}
	d := xml.NewDecoder(br)
	d.CharsetReader = textenc.CharsetReader
	return &tokens{d: d, max: lim.depth}
}

func (t *tokens) next() (xml.Token, error) {
	tok, err := t.d.Token()
	if err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("%w: unexpected end of XML", ErrBadResponse)
		}
		if errors.Is(err, ErrTooLarge) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	switch tok.(type) {
	case xml.StartElement:
		t.depth++
		if t.max >= 0 && t.depth > t.max {
			return nil, fmt.Errorf("%w: XML nested more than %d deep", ErrTooLarge, t.max)
		}
	case xml.EndElement:
		t.depth--
	}
	return tok, nil
}

// root returns the first start element.
func (t *tokens) root() (xml.StartElement, error) {
	for {
		tok, err := t.next()
		if err != nil {
			return xml.StartElement{}, err
		}
		if s, ok := tok.(xml.StartElement); ok {
			return s, nil
		}
	}
}

// skip reads to the end of the element whose start was just read.
func (t *tokens) skip() error {
	for n := 1; n > 0; {
		tok, err := t.next()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			n++
		case xml.EndElement:
			n--
		}
	}
	return nil
}

// text returns the character data of the element whose start was just
// read, nested elements included, up to max bytes (negative: no limit).
func (t *tokens) text(max int) (string, error) {
	var b strings.Builder
	for n := 1; ; {
		tok, err := t.next()
		if err != nil {
			return "", err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			n++
		case xml.EndElement:
			n--
			if n == 0 {
				return b.String(), nil
			}
		case xml.CharData:
			if max >= 0 && b.Len()+len(v) > max {
				return "", fmt.Errorf("%w: text over %d bytes", ErrTooLarge, max)
			}
			b.Write(v)
		}
	}
}

// condition reads the DAV:error element whose start was just read to its
// end and returns the name of the child that says what failed: the first
// in the DAV, CalDAV or CardDAV namespace, else the first child. SabreDAV
// puts elements of its own before the DAV condition.
func (t *tokens) condition() (xml.Name, error) {
	var name xml.Name
	std := false
	for n := 1; n > 0; {
		tok, err := t.next()
		if err != nil {
			return xml.Name{}, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			if n == 1 && !std {
				switch v.Name.Space {
				case davxml.NSDAV, davxml.NSCalDAV, davxml.NSCardDAV:
					name, std = v.Name, true
				default:
					if name.Local == "" {
						name = v.Name
					}
				}
			}
			n++
		case xml.EndElement:
			n--
		}
	}
	return name, nil
}

const nsXML = "http://www.w3.org/XML/1998/namespace"

// inner re-serializes the content of the element whose start was just
// read as self-contained XML: each top-level child element declares its
// namespace with xmlns, nested ones when it changes, and namespaced
// attributes get their own prefixes. Comments and processing
// instructions are dropped. At most max bytes (negative: no limit).
func (t *tokens) inner(max int) ([]byte, error) {
	var b bytes.Buffer
	var spaces []string // default namespace of each open element
	for {
		tok, err := t.next()
		if err != nil {
			return nil, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			b.WriteByte('<')
			b.WriteString(v.Name.Local)
			if len(spaces) == 0 || spaces[len(spaces)-1] != v.Name.Space {
				b.WriteString(` xmlns="`)
				b.WriteString(davxml.EscapeAttr(v.Name.Space))
				b.WriteByte('"')
			}
			spaces = append(spaces, v.Name.Space)
			k := 0
			for _, a := range v.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					continue
				}
				b.WriteByte(' ')
				switch a.Name.Space {
				case "":
				case nsXML, "xml":
					b.WriteString("xml:")
				default:
					p := "a" + strconv.Itoa(k)
					k++
					b.WriteString("xmlns:" + p + `="` + davxml.EscapeAttr(a.Name.Space) + `" ` + p + ":")
				}
				b.WriteString(a.Name.Local)
				b.WriteString(`="`)
				b.WriteString(davxml.EscapeAttr(a.Value))
				b.WriteByte('"')
			}
			b.WriteByte('>')
		case xml.EndElement:
			if len(spaces) == 0 {
				return b.Bytes(), nil
			}
			spaces = spaces[:len(spaces)-1]
			b.WriteString("</")
			b.WriteString(v.Name.Local)
			b.WriteByte('>')
		case xml.CharData:
			b.WriteString(davxml.EscapeText(string(v)))
		}
		if max >= 0 && b.Len() > max {
			return nil, fmt.Errorf("%w: property value over %d bytes", ErrTooLarge, max)
		}
	}
}

func isDAV(n xml.Name, local string) bool { return n.Space == NS && n.Local == local }

// msResponse is one DAV:response of a multistatus.
type msResponse struct {
	hrefs  []string
	status int // the response's own status; 0 when it has propstats
	props  []Prop
	pcond  []xml.Name // per property: its propstat's DAV:error condition
	pdesc  []string   // per property: its propstat's responsedescription
	cond   xml.Name
	desc   string
}

type multistatus struct {
	responses []msResponse
	syncToken string
}

// parseMultistatus reads a 207 body.
func parseMultistatus(r io.Reader, lim *limits) (*multistatus, error) {
	t := newTokens(r, lim)
	root, err := t.root()
	if err != nil {
		return nil, err
	}
	if !isDAV(root.Name, "multistatus") {
		return nil, fmt.Errorf("%w: root element is %s, not DAV:multistatus", ErrBadResponse, condString(root.Name))
	}
	ms := &multistatus{}
	var n msCount
	for {
		tok, err := t.next()
		if err != nil {
			return nil, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			switch {
			case isDAV(v.Name, "response"):
				if lim.responses >= 0 && len(ms.responses) >= lim.responses {
					return nil, fmt.Errorf("%w: more than %d responses", ErrTooLarge, lim.responses)
				}
				resp, err := readResponse(t, lim, &n)
				if err != nil {
					return nil, err
				}
				ms.responses = append(ms.responses, resp)
			case isDAV(v.Name, "sync-token"):
				s, err := t.text(lim.prop)
				if err != nil {
					return nil, err
				}
				ms.syncToken = strings.TrimSpace(s)
			default:
				if err := t.skip(); err != nil {
					return nil, err
				}
			}
		case xml.EndElement:
			return ms, nil
		}
	}
}

// msCount counts what was read so far in one multistatus. Each href
// becomes a Resource or a PathStatus, so hrefs share the responses limit;
// properties have propLimit.
type msCount struct{ hrefs, props int }

// propLimit is the most properties in one multistatus, or -1: ten per
// response, and never fewer than a million, so a small MaxResponses does
// not refuse wide listings.
func (lim *limits) propLimit() int {
	if lim.responses < 0 {
		return -1
	}
	return max(10*lim.responses, minPropLimit)
}

// minPropLimit is the least propLimit; a variable for tests.
var minPropLimit = 1000000

// readResponse reads one DAV:response.
func readResponse(t *tokens, lim *limits, n *msCount) (msResponse, error) {
	var r msResponse
	for {
		tok, err := t.next()
		if err != nil {
			return r, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			switch {
			case isDAV(v.Name, "href"):
				if lim.responses >= 0 && n.hrefs >= lim.responses {
					return r, fmt.Errorf("%w: more than %d hrefs", ErrTooLarge, lim.responses)
				}
				n.hrefs++
				s, err := t.text(lim.prop)
				if err != nil {
					return r, err
				}
				r.hrefs = append(r.hrefs, strings.TrimSpace(s))
			case isDAV(v.Name, "status"):
				s, err := t.text(lim.prop)
				if err != nil {
					return r, err
				}
				r.status = parseStatusLine(s)
			case isDAV(v.Name, "propstat"):
				props, cond, desc, err := readPropstat(t, lim, n)
				if err != nil {
					return r, err
				}
				r.props = append(r.props, props...)
				for range props {
					r.pcond = append(r.pcond, cond)
					r.pdesc = append(r.pdesc, desc)
				}
			case isDAV(v.Name, "error"):
				if r.cond, err = t.condition(); err != nil {
					return r, err
				}
			case isDAV(v.Name, "responsedescription"):
				if r.desc, err = t.text(lim.prop); err != nil {
					return r, err
				}
				r.desc = strings.TrimSpace(r.desc)
			default:
				if err := t.skip(); err != nil {
					return r, err
				}
			}
		case xml.EndElement:
			if len(r.hrefs) == 0 {
				return r, fmt.Errorf("%w: response without href", ErrBadResponse)
			}
			return r, nil
		}
	}
}

func readPropstat(t *tokens, lim *limits, n *msCount) (props []Prop, cond xml.Name, desc string, err error) {
	maxProps := lim.propLimit()
	status := 0
	for {
		tok, err := t.next()
		if err != nil {
			return nil, cond, desc, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			switch {
			case isDAV(v.Name, "prop"):
				for done := false; !done; {
					tok, err := t.next()
					if err != nil {
						return nil, cond, desc, err
					}
					switch s := tok.(type) {
					case xml.StartElement:
						if maxProps >= 0 && n.props >= maxProps {
							return nil, cond, desc, fmt.Errorf("%w: more than %d properties", ErrTooLarge, maxProps)
						}
						n.props++
						val, err := t.inner(lim.prop)
						if err != nil {
							return nil, cond, desc, err
						}
						props = append(props, Prop{Name: s.Name, Value: val})
					case xml.EndElement:
						done = true
					}
				}
			case isDAV(v.Name, "status"):
				s, err := t.text(lim.prop)
				if err != nil {
					return nil, cond, desc, err
				}
				status = parseStatusLine(s)
			case isDAV(v.Name, "error"):
				if cond, err = t.condition(); err != nil {
					return nil, cond, desc, err
				}
			case isDAV(v.Name, "responsedescription"):
				if desc, err = t.text(lim.prop); err != nil {
					return nil, cond, desc, err
				}
			default:
				if err := t.skip(); err != nil {
					return nil, cond, desc, err
				}
			}
		case xml.EndElement:
			for i := range props {
				props[i].StatusCode = status
			}
			return props, cond, strings.TrimSpace(desc), nil
		}
	}
}

// parseStatusLine reads the code from "HTTP/1.1 404 Not Found"; 0 when
// there is none.
func parseStatusLine(s string) int {
	f := strings.Fields(s)
	if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/") {
		return 0
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 100 || n > 999 {
		return 0
	}
	return n
}

// parseErrorBody returns the condition of a DAV:error root, or zero.
func parseErrorBody(b []byte) xml.Name {
	t := newTokens(bytes.NewReader(b), &limits{body: -1, responses: -1, prop: -1, depth: DefaultMaxDepth})
	root, err := t.root()
	if err != nil || !isDAV(root.Name, "error") {
		return xml.Name{}
	}
	n, _ := t.condition()
	return n
}

// childNames returns the names of the top-level elements in an inner
// XML value.
func childNames(v []byte) []xml.Name {
	d := xml.NewDecoder(bytes.NewReader(v))
	var out []xml.Name
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return out
		}
		switch s := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				out = append(out, s.Name)
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
}

// charData returns the character data of an inner XML value.
func charData(v []byte) string {
	d := xml.NewDecoder(bytes.NewReader(v))
	d.Strict = false
	var b strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			return b.String()
		}
		if c, ok := tok.(xml.CharData); ok {
			b.Write(c)
		}
	}
}

// hrefsIn returns the text of the DAV:href elements at any depth of an
// inner XML value.
func hrefsIn(v []byte) []string {
	d := xml.NewDecoder(bytes.NewReader(v))
	var out []string
	var cur *strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			return out
		}
		switch s := tok.(type) {
		case xml.StartElement:
			if isDAV(s.Name, "href") {
				cur = &strings.Builder{}
			}
		case xml.CharData:
			if cur != nil {
				cur.Write(s)
			}
		case xml.EndElement:
			if isDAV(s.Name, "href") && cur != nil {
				out = append(out, strings.TrimSpace(cur.String()))
				cur = nil
			}
		}
	}
}
