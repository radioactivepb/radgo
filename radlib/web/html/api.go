package html

import (
	"errors"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// Parser holds parsing options. The zero value parses like a browser with
// scripting enabled. Parse methods read the Parser's fields at each call
// and do not change them, so one Parser may be used from several
// goroutines.
type Parser struct {
	// ScriptingDisabled parses <noscript> contents as markup, as a
	// browser with scripting off does. With scripting enabled (the
	// default) they are raw text.
	ScriptingDisabled bool
	// Encoding is the character encoding given by the transport layer
	// (for example the charset parameter of Content-Type). When empty,
	// Parse sniffs: BOM, then <meta charset> in the first 1024 bytes,
	// then windows-1252.
	Encoding string
	// IframeSrcdoc marks the document as an iframe srcdoc document,
	// which is never in quirks mode.
	IframeSrcdoc bool
	// MaxDepth limits the depth of the stack of open elements, as
	// browsers do (Chrome and WebKit stop at 512). Once the stack is
	// that deep, further start tags that would open an element are
	// ignored until it shrinks, and the list of active formatting
	// elements and the work spent re-opening them are bounded too.
	// Without such limits misnested formatting elements take quadratic
	// time and memory. Zero means DefaultMaxDepth; a negative value
	// removes the limits (only for trusted input). Raising MaxDepth
	// makes selectors such as div:has(div div) costly on deep
	// documents: 58 s on a 1 MB document at MaxDepth 100000.
	MaxDepth int
	// MaxBytes bounds the input Parse reads from r, in bytes; a longer
	// input gives ErrTooLarge. Zero means DefaultMaxBytes; a negative
	// value or math.MaxInt64 means no limit (Parse still holds the whole input in
	// memory). It does not apply to ParseString or DecodeAndParse, whose
	// input the caller already holds.
	MaxBytes int64
}

// DefaultMaxDepth is the MaxDepth used when Parser.MaxDepth is zero.
const DefaultMaxDepth = 512

// DefaultMaxBytes is the input limit, in bytes, of Parse when
// Parser.MaxBytes is zero, and of NewTokenizer (256 MiB).
const DefaultMaxBytes = 256 << 20

// ErrTooLarge is returned by Parse and NewTokenizer for input over their
// byte limit (Parser.MaxBytes, DefaultMaxBytes).
var ErrTooLarge = errors.New("html: input too large")

// readAll reads r to the end, failing with ErrTooLarge past max bytes
// (max < 0 or math.MaxInt64: no limit; max+1 would overflow).
func readAll(r io.Reader, max int64) ([]byte, error) {
	if max < 0 || max == math.MaxInt64 {
		return io.ReadAll(r)
	}
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooLarge
	}
	return b, nil
}

func (o *Parser) newBuilder(s string) *treeBuilder {
	p := newTreeBuilder(s, !o.ScriptingDisabled)
	p.srcdoc = o.IframeSrcdoc
	switch {
	case o.MaxDepth == 0:
		p.maxDepth = DefaultMaxDepth
	case o.MaxDepth > 0:
		p.maxDepth = o.MaxDepth
	}
	return p
}

// Parse parses a complete HTML document from r with the zero Parser, so
// input over DefaultMaxBytes gives ErrTooLarge.
func Parse(r io.Reader) (*Node, error) {
	var p Parser
	return p.Parse(r)
}

// ParseString parses a document that is already decoded text.
func ParseString(s string) *Node {
	var p Parser
	return p.ParseString(s)
}

// Parse reads all of r into memory, decodes it (see Parser.Encoding) and
// parses it into a document node. Input over MaxBytes gives ErrTooLarge.
func (o *Parser) Parse(r io.Reader) (*Node, error) {
	max := o.MaxBytes
	if max == 0 {
		max = DefaultMaxBytes
	}
	b, err := readAll(r, max)
	if err != nil {
		return nil, err
	}
	doc, _ := o.parseBytes(b)
	return doc, nil
}

// parseBytes decodes and parses b. When the encoding was a guess and a
// <meta> in the document names a different one, it parses again with
// that encoding ("changing the encoding while parsing", which browsers
// do by reloading).
func (o *Parser) parseBytes(b []byte) (*Node, *textenc.Encoding) {
	text, enc, tentative := sniffDecode(b, o.Encoding)
	p := o.newBuilder(text)
	p.run()
	if tentative && p.metaCharset != "" {
		if e := textenc.Lookup(p.metaCharset); e != nil {
			e = fixMetaEncoding(e)
			if e != enc && enc.Name() != "UTF-16BE" && enc.Name() != "UTF-16LE" {
				return o.ParseString(e.DecodeString(b)), e
			}
		}
	}
	return p.doc, enc
}

// DecodeAndParse is Parse for bytes already in memory; it also returns
// the encoding that was used.
func (o *Parser) DecodeAndParse(b []byte) (*Node, *textenc.Encoding) {
	return o.parseBytes(b)
}

// ParseString parses decoded text into a document node.
func (o *Parser) ParseString(s string) *Node {
	p := o.newBuilder(s)
	p.run()
	return p.doc
}

// ParseFragment parses s as the inner HTML of context (the HTML fragment
// parsing algorithm) and returns the resulting nodes, detached. A nil
// context means a <body> element.
func ParseFragment(s string, context *Node) []*Node {
	var p Parser
	return p.ParseFragment(s, context)
}

// ParseFragment is the package-level ParseFragment with p's options. The
// context element's document quirks mode can be given via Mode on the
// context's root document node, if it is attached to one.
func (o *Parser) ParseFragment(s string, context *Node) []*Node {
	if context == nil {
		context = &Node{Type: ElementNode, Data: "body", Namespace: HTMLNS}
	}
	p := o.newBuilder(s)
	p.context = context
	for a := context; a != nil; a = a.Parent {
		if a.Type == DocumentNode {
			p.doc.Mode = a.Mode
		}
	}
	if context.Namespace == HTMLNS {
		switch context.Data {
		case "title", "textarea":
			p.z.SetState(RCDATAState)
		case "style", "xmp", "iframe", "noembed", "noframes":
			p.z.SetState(RAWTEXTState)
		case "script":
			p.z.SetState(ScriptDataState)
		case "noscript":
			if p.scripting {
				p.z.SetState(RAWTEXTState)
			}
		case "plaintext":
			p.z.SetState(PLAINTEXTState)
		}
	}
	root := &Node{Type: ElementNode, Data: "html", Namespace: HTMLNS}
	p.doc.AppendChild(root)
	p.push(root)
	if context.IsHTML("template") {
		p.tmplModes = append(p.tmplModes, inTemplateIM)
	}
	p.resetInsertionMode()
	for a := context; a != nil; a = a.Parent {
		if a.IsHTML("form") {
			p.form = a
			break
		}
	}
	p.run()
	var out []*Node
	for c := root.FirstChild; c != nil; c = root.FirstChild {
		root.RemoveChild(c)
		out = append(out, c)
	}
	return out
}
