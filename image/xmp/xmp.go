// Package xmp reads and writes XMP metadata packets (ISO 16684-1): the
// RDF/XML that cameras, photo editors and PDF tools embed for titles,
// descriptions, keywords, creators, rights, ratings and much more.
//
// Parse turns a packet into a list of properties with their values:
// simple text, structures, and arrays (unordered Bag, ordered Seq, and
// Alt, used for language alternatives). Text, Strings and LangAlt read
// the common shapes in one call:
//
//	p, err := xmp.Parse(data)
//	title := p.Text(xmp.NsDC, "title")       // x-default of a language alternative
//	keywords := p.Strings(xmp.NsDC, "subject")
//	rating := p.Text(xmp.NsXMP, "Rating")
//
// A Packet can be changed with Set and Delete and written back with
// Marshal; locating packets inside image files is the job of image/meta.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package xmp

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

// Namespace URIs of common XMP schemas.
const (
	NsRDF        = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	NsXML        = "http://www.w3.org/XML/1998/namespace"
	NsX          = "adobe:ns:meta/"
	NsDC         = "http://purl.org/dc/elements/1.1/"
	NsXMP        = "http://ns.adobe.com/xap/1.0/"
	NsXMPRights  = "http://ns.adobe.com/xap/1.0/rights/"
	NsXMPMM      = "http://ns.adobe.com/xap/1.0/mm/"
	NsPhotoshop  = "http://ns.adobe.com/photoshop/1.0/"
	NsTIFF       = "http://ns.adobe.com/tiff/1.0/"
	NsExif       = "http://ns.adobe.com/exif/1.0/"
	NsExifEX     = "http://cipa.jp/exif/1.0/"
	NsAux        = "http://ns.adobe.com/exif/1.0/aux/"
	NsIPTCCore   = "http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/"
	NsIPTCExt    = "http://iptc.org/std/Iptc4xmpExt/2008-02-29/"
	NsLightroom  = "http://ns.adobe.com/lightroom/1.0/"
	NsPDF        = "http://ns.adobe.com/pdf/1.3/"
	NsXMPNote    = "http://ns.adobe.com/xmp/note/"
	NsCameraRaw  = "http://ns.adobe.com/camera-raw-settings/1.0/"
	NsGPano      = "http://ns.google.com/photos/1.0/panorama/"
	NsMWGRegions = "http://www.metadataworkinggroup.com/schemas/regions/"
)

// Kind is the shape of a Value.
type Kind uint8

// Value kinds.
const (
	Simple Kind = iota // text (or a URI when IsURI)
	Struct             // named fields
	Bag                // unordered array
	Seq                // ordered array
	Alt                // alternatives, usually by xml:lang
)

// String returns the kind's name: "simple", "struct", "bag", "seq" or "alt".
func (k Kind) String() string {
	return [...]string{"simple", "struct", "bag", "seq", "alt"}[k]
}

// A Property is a named value. NS is the namespace URI and Name the
// local name, as in {NsDC, "title"}.
type Property struct {
	NS, Name string
	Value    Value
}

// A Value is the value of a property, array item or structure field.
type Value struct {
	Kind   Kind
	Text   string     // Simple
	IsURI  bool       // Simple: given as rdf:resource
	Lang   string     // the xml:lang qualifier, if any
	Fields []Property // Struct
	Items  []Value    // Bag, Seq, Alt
	// Qualifiers other than xml:lang (rare).
	Qualifiers []Property
}

// Field returns a structure's field, or nil.
func (v *Value) Field(ns, name string) *Value {
	for i := range v.Fields {
		if v.Fields[i].NS == ns && v.Fields[i].Name == name {
			return &v.Fields[i].Value
		}
	}
	return nil
}

// Packet is a parsed XMP packet: its top-level properties in document
// order, and the namespace prefixes it used.
type Packet struct {
	Properties []Property
	// Prefixes maps namespace URIs to the prefixes the packet declared,
	// which Marshal reuses; well-known namespaces have defaults.
	Prefixes map[string]string
	// About is the rdf:about attribute of the descriptions, usually "".
	About string
}

// ErrFormat reports data that is not an XMP packet.
var ErrFormat = errors.New("xmp: not an XMP packet")

// Get returns the value of a top-level property, or nil.
func (p *Packet) Get(ns, name string) *Value {
	for i := range p.Properties {
		if p.Properties[i].NS == ns && p.Properties[i].Name == name {
			return &p.Properties[i].Value
		}
	}
	return nil
}

// Text returns a property as one string: a simple value's text, the
// "x-default" (else the first) entry of a language alternative, or the
// first item of an array. It returns "" when the property is absent.
func (p *Packet) Text(ns, name string) string {
	v := p.Get(ns, name)
	if v == nil {
		return ""
	}
	return v.text()
}

func (v *Value) text() string {
	switch v.Kind {
	case Simple:
		return v.Text
	case Alt, Bag, Seq:
		if len(v.Items) == 0 {
			return ""
		}
		for _, it := range v.Items {
			if it.Lang == "x-default" {
				return it.text()
			}
		}
		return v.Items[0].text()
	}
	return ""
}

// Strings returns the items of an array property as text, or a simple
// property as a one-item slice; nil when absent.
func (p *Packet) Strings(ns, name string) []string {
	v := p.Get(ns, name)
	if v == nil {
		return nil
	}
	if v.Kind == Simple {
		if v.Text == "" {
			return nil
		}
		return []string{v.Text}
	}
	var out []string
	for _, it := range v.Items {
		if t := it.text(); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// LangAlt returns a language alternative as a map from language tag to
// text ("x-default" is the default language).
func (p *Packet) LangAlt(ns, name string) map[string]string {
	v := p.Get(ns, name)
	if v == nil {
		return nil
	}
	out := map[string]string{}
	if v.Kind == Simple {
		lang := v.Lang
		if lang == "" {
			lang = "x-default"
		}
		out[lang] = v.Text
		return out
	}
	for _, it := range v.Items {
		lang := it.Lang
		if lang == "" {
			lang = "x-default"
		}
		out[lang] = it.text()
	}
	return out
}

// Set adds a property or replaces its value.
func (p *Packet) Set(ns, name string, v Value) {
	if old := p.Get(ns, name); old != nil {
		*old = v
		return
	}
	p.Properties = append(p.Properties, Property{NS: ns, Name: name, Value: v})
}

// Delete removes a property and reports whether it was there.
func (p *Packet) Delete(ns, name string) bool {
	for i := range p.Properties {
		if p.Properties[i].NS == ns && p.Properties[i].Name == name {
			p.Properties = slices.Delete(p.Properties, i, i+1)
			return true
		}
	}
	return false
}

// SimpleValue returns a text value.
func SimpleValue(s string) Value { return Value{Kind: Simple, Text: s} }

// ArrayValue returns a Bag, Seq or Alt of text items.
func ArrayValue(kind Kind, items ...string) Value {
	v := Value{Kind: kind}
	for _, s := range items {
		v.Items = append(v.Items, Value{Kind: Simple, Text: s})
	}
	return v
}

// LangAltValue returns a language alternative with one default text, as
// dc:title, dc:description and dc:rights use.
func LangAltValue(text string) Value {
	return Value{Kind: Alt, Items: []Value{{Kind: Simple, Text: text, Lang: "x-default"}}}
}

// maxDepth bounds nesting of structures and arrays.
const maxDepth = 64

// Parse parses an XMP packet: an <x:xmpmeta> or bare <rdf:RDF> element,
// with or without the <?xpacket?> wrapper. Leading and trailing bytes
// around the XML (padding, a byte-order mark) are ignored.
func Parse(data []byte) (*Packet, error) {
	if i := bytes.Index(data, []byte("<")); i > 0 {
		data = data[i:]
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		// XMP is UTF-8 (or UTF-16, which encoding/xml rejects anyway).
		if strings.EqualFold(label, "utf-8") || strings.EqualFold(label, "utf8") {
			return r, nil
		}
		return nil, fmt.Errorf("xmp: unsupported encoding %q", label)
	}
	p := &Packet{Prefixes: map[string]string{}}
	idx := map[[2]string]int{} // (NS, Name) -> index in p.Properties
	found := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if found {
				break // trailing garbage after the RDF
			}
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		p.notePrefixes(se)
		if se.Name.Space == NsRDF && se.Name.Local == "RDF" {
			found = true
			if err := p.parseRDF(d, idx); err != nil {
				return nil, err
			}
		}
	}
	if !found {
		return nil, ErrFormat
	}
	return p, nil
}

func (p *Packet) notePrefixes(se xml.StartElement) {
	for _, a := range se.Attr {
		if a.Name.Space == "xmlns" && a.Value != "" {
			if _, ok := p.Prefixes[a.Value]; !ok {
				p.Prefixes[a.Value] = a.Name.Local
			}
		}
	}
}

func (p *Packet) parseRDF(d *xml.Decoder, idx map[[2]string]int) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrFormat, err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			p.notePrefixes(t)
			if t.Name.Space == NsRDF && t.Name.Local == "Description" {
				for _, a := range t.Attr {
					if a.Name.Space == NsRDF && a.Name.Local == "about" && a.Value != "" {
						p.About = a.Value
					}
				}
				var props []Property
				if err := p.parseNodeElement(d, t, &props, 0); err != nil {
					return err
				}
				for _, pr := range props {
					p.merge(pr, idx)
				}
			} else if err := d.Skip(); err != nil {
				return fmt.Errorf("%w: %v", ErrFormat, err)
			}
		}
	}
}

// merge adds a top-level property; a repeated one replaces the earlier.
// idx indexes p.Properties by (NS, Name), so parsing N properties is
// linear rather than a Get scan per property (#269).
func (p *Packet) merge(pr Property, idx map[[2]string]int) {
	k := [2]string{pr.NS, pr.Name}
	if i, ok := idx[k]; ok {
		p.Properties[i].Value = pr.Value
		return
	}
	idx[k] = len(p.Properties)
	p.Properties = append(p.Properties, pr)
}

// isPropAttr reports whether an attribute is a property (not RDF syntax,
// a namespace declaration or xml:lang).
func isPropAttr(a xml.Attr) bool {
	switch a.Name.Space {
	case "xmlns", NsRDF, NsXML, "xml", "":
		return false
	}
	return validName(a.Name)
}

// validName reports a property name XMP allows: a namespace URI and an
// XML local name (lenient parsing lets malformed names through).
func validName(n xml.Name) bool {
	if n.Space == "" || n.Local == "" {
		return false
	}
	for i, r := range n.Local {
		ok := r == '_' || unicode.IsLetter(r) ||
			(i > 0 && (r == '-' || r == '.' || unicode.IsDigit(r) || unicode.IsMark(r)))
		if !ok {
			return false
		}
	}
	return true
}

// parseNodeElement reads the attributes and child property elements of a
// node element (rdf:Description or a typed node) up to its end tag.
func (p *Packet) parseNodeElement(d *xml.Decoder, se xml.StartElement, props *[]Property, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("%w: nested too deeply", ErrFormat)
	}
	for _, a := range se.Attr {
		if isPropAttr(a) {
			*props = append(*props, Property{NS: a.Name.Space, Name: a.Name.Local, Value: Value{Kind: Simple, Text: a.Value}})
		}
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrFormat, err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			p.notePrefixes(t)
			v, err := p.parseProperty(d, t, depth+1)
			if err != nil {
				return err
			}
			if validName(t.Name) && t.Name.Space != NsRDF || t.Name.Space == NsRDF && t.Name.Local == "value" {
				*props = append(*props, Property{NS: t.Name.Space, Name: t.Name.Local, Value: v})
			}
		}
	}
}

// parseProperty reads a property element's value up to its end tag.
func (p *Packet) parseProperty(d *xml.Decoder, se xml.StartElement, depth int) (Value, error) {
	if depth > maxDepth {
		return Value{}, fmt.Errorf("%w: nested too deeply", ErrFormat)
	}
	var v Value
	resource := false
	var attrFields []Property
	for _, a := range se.Attr {
		switch {
		case (a.Name.Space == NsXML || a.Name.Space == "xml") && a.Name.Local == "lang":
			v.Lang = a.Value
		case a.Name.Space == NsRDF && a.Name.Local == "resource":
			v.Text, v.IsURI = a.Value, true
		case a.Name.Space == NsRDF && a.Name.Local == "parseType" && a.Value == "Resource":
			resource = true
		case isPropAttr(a):
			attrFields = append(attrFields, Property{NS: a.Name.Space, Name: a.Name.Local, Value: Value{Kind: Simple, Text: a.Value}})
		}
	}
	if resource || len(attrFields) > 0 {
		// A structure: parseType="Resource" with field elements, or
		// fields given as attributes of an empty property element.
		v.Kind = Struct
		v.Fields = attrFields
		if err := p.parseNodeElement(d, xml.StartElement{}, &v.Fields, depth); err != nil {
			return v, err
		}
		return p.liftRDFValue(v), nil
	}
	var text strings.Builder
	child := false // a child element gave the value; ignore text around it
	for {
		tok, err := d.Token()
		if err != nil {
			return v, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if !child && !v.IsURI {
				v.Text = text.String()
			}
			return v, nil
		case xml.StartElement:
			p.notePrefixes(t)
			child = true
			switch {
			case t.Name.Space == NsRDF && (t.Name.Local == "Bag" || t.Name.Local == "Seq" || t.Name.Local == "Alt"):
				v.Kind = map[string]Kind{"Bag": Bag, "Seq": Seq, "Alt": Alt}[t.Name.Local]
				items, err := p.parseArray(d, depth)
				if err != nil {
					return v, err
				}
				v.Items = items
			default:
				// rdf:Description or a typed node: a structure.
				lang := v.Lang
				v = Value{Kind: Struct, Lang: lang}
				if err := p.parseNodeElement(d, t, &v.Fields, depth); err != nil {
					return v, err
				}
				v = p.liftRDFValue(v)
			}
		}
	}
}

// liftRDFValue turns a structure with an rdf:value field into that value
// with the other fields as qualifiers.
func (p *Packet) liftRDFValue(v Value) Value {
	for i, f := range v.Fields {
		if f.NS == NsRDF && f.Name == "value" {
			out := f.Value
			if out.Lang == "" {
				out.Lang = v.Lang
			}
			for j, q := range v.Fields {
				if j == i {
					continue
				}
				if (q.NS == NsXML || q.NS == "xml") && q.Name == "lang" {
					out.Lang = q.Value.Text
					continue
				}
				out.Qualifiers = append(out.Qualifiers, q)
			}
			return out
		}
	}
	return v
}

func (p *Packet) parseArray(d *xml.Decoder, depth int) ([]Value, error) {
	var items []Value
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return items, nil
		case xml.StartElement:
			p.notePrefixes(t)
			v, err := p.parseProperty(d, t, depth+1)
			if err != nil {
				return nil, err
			}
			if t.Name.Space == NsRDF && t.Name.Local == "li" {
				items = append(items, v)
			}
		}
	}
}
