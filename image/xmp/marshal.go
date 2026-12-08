package xmp

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
)

var defaultPrefixes = map[string]string{
	NsRDF: "rdf", NsX: "x", NsDC: "dc", NsXMP: "xmp", NsXMPRights: "xmpRights",
	NsXMPMM: "xmpMM", NsPhotoshop: "photoshop", NsTIFF: "tiff", NsExif: "exif",
	NsExifEX: "exifEX", NsAux: "aux", NsIPTCCore: "Iptc4xmpCore", NsIPTCExt: "Iptc4xmpExt",
	NsLightroom: "lr", NsPDF: "pdf", NsXMPNote: "xmpNote", NsCameraRaw: "crs",
	NsGPano: "GPano", NsMWGRegions: "mwg-rs",
}

// Marshal returns the packet as RDF/XML in an <x:xmpmeta> element wrapped
// in <?xpacket?> processing instructions, ready to embed in a file.
// Properties without a namespace or with a name that is not an XML name
// are left out.
func (p *Packet) Marshal() []byte {
	prefix := p.assignPrefixes()
	var b bytes.Buffer
	b.WriteString("<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n")
	b.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/">` + "\n")
	b.WriteString(` <rdf:RDF xmlns:rdf="` + NsRDF + `">` + "\n")
	b.WriteString(`  <rdf:Description rdf:about="`)
	escape(&b, p.About)
	b.WriteByte('"')
	var nss []string
	for ns := range prefix {
		if ns != NsRDF && ns != NsX {
			nss = append(nss, ns)
		}
	}
	slices.SortFunc(nss, func(a, b string) int { return strings.Compare(prefix[a], prefix[b]) })
	for _, ns := range nss {
		fmt.Fprintf(&b, "\n    xmlns:%s=\"", prefix[ns])
		escape(&b, ns)
		b.WriteByte('"')
	}
	b.WriteString(">\n")
	for _, pr := range p.Properties {
		writeProp(&b, prefix, pr, 3)
	}
	b.WriteString("  </rdf:Description>\n </rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return b.Bytes()
}

func (p *Packet) assignPrefixes() map[string]string {
	used := map[string]bool{NsRDF: true}
	var walk func(v *Value)
	walk = func(v *Value) {
		for i := range v.Fields {
			used[v.Fields[i].NS] = true
			walk(&v.Fields[i].Value)
		}
		for i := range v.Qualifiers {
			used[v.Qualifiers[i].NS] = true
			walk(&v.Qualifiers[i].Value)
		}
		for i := range v.Items {
			walk(&v.Items[i])
		}
	}
	for i := range p.Properties {
		used[p.Properties[i].NS] = true
		walk(&p.Properties[i].Value)
	}
	prefix := map[string]string{}
	taken := map[string]bool{"x": true, "rdf": true, "xml": true, "xmlns": true}
	var nss []string
	for ns := range used {
		nss = append(nss, ns)
	}
	slices.Sort(nss)
	pick := func(ns, want string) bool {
		if want == "" || taken[want] || !validPrefix(want) {
			return false
		}
		prefix[ns], taken[want] = want, true
		return true
	}
	prefix[NsRDF] = "rdf"
	for _, ns := range nss {
		if ns == NsRDF {
			continue
		}
		if !pick(ns, p.Prefixes[ns]) && !pick(ns, defaultPrefixes[ns]) {
			for i := 1; !pick(ns, fmt.Sprintf("ns%d", i)); i++ {
			}
		}
	}
	return prefix
}

func validPrefix(s string) bool {
	for i, r := range s {
		ok := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(i > 0 && (r == '-' || r == '.' || (r >= '0' && r <= '9')))
		if !ok {
			return false
		}
	}
	return s != "" && !strings.HasPrefix(strings.ToLower(s), "xml")
}

func escape(b *bytes.Buffer, s string) {
	xml.EscapeText(b, []byte(s))
}

func indent(b *bytes.Buffer, n int) {
	for range n {
		b.WriteByte(' ')
	}
}

func writeProp(b *bytes.Buffer, prefix map[string]string, pr Property, depth int) {
	if !validName(xml.Name{Space: pr.NS, Local: pr.Name}) {
		return // cannot be written as XML
	}
	name := prefix[pr.NS] + ":" + pr.Name
	writeValue(b, prefix, name, &pr.Value, depth)
}

// writeValue writes <name ...>value</name>.
func writeValue(b *bytes.Buffer, prefix map[string]string, name string, v *Value, depth int) {
	indent(b, depth)
	b.WriteString("<" + name)
	if v.Lang != "" {
		b.WriteString(` xml:lang="`)
		escape(b, v.Lang)
		b.WriteByte('"')
	}
	if len(v.Qualifiers) > 0 {
		// Qualified value: rdf:value plus the qualifiers as fields.
		b.WriteString(" rdf:parseType=\"Resource\">\n")
		inner := *v
		inner.Qualifiers, inner.Lang = nil, ""
		writeValue(b, prefix, "rdf:value", &inner, depth+1)
		for _, q := range v.Qualifiers {
			writeProp(b, prefix, q, depth+1)
		}
		indent(b, depth)
		b.WriteString("</" + name + ">\n")
		return
	}
	switch v.Kind {
	case Simple:
		if v.IsURI {
			b.WriteString(` rdf:resource="`)
			escape(b, v.Text)
			b.WriteString("\"/>\n")
			return
		}
		b.WriteByte('>')
		escape(b, v.Text)
		b.WriteString("</" + name + ">\n")
	case Struct:
		b.WriteString(" rdf:parseType=\"Resource\">\n")
		for _, f := range v.Fields {
			writeProp(b, prefix, f, depth+1)
		}
		indent(b, depth)
		b.WriteString("</" + name + ">\n")
	default:
		arr := map[Kind]string{Bag: "rdf:Bag", Seq: "rdf:Seq", Alt: "rdf:Alt"}[v.Kind]
		b.WriteString(">\n")
		indent(b, depth+1)
		b.WriteString("<" + arr + ">\n")
		for i := range v.Items {
			writeValue(b, prefix, "rdf:li", &v.Items[i], depth+2)
		}
		indent(b, depth+1)
		b.WriteString("</" + arr + ">\n")
		indent(b, depth)
		b.WriteString("</" + name + ">\n")
	}
}
