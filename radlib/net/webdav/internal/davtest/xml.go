package davtest

import (
	"encoding/xml"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// elem is a generic request element.
type elem struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []elem     `xml:",any"`
	Text     string     `xml:",chardata"`
	Inner    []byte     `xml:",innerxml"`
}

func (e *elem) child(space, local string) *elem {
	for i := range e.Children {
		if e.Children[i].XMLName.Space == space && e.Children[i].XMLName.Local == local {
			return &e.Children[i]
		}
	}
	return nil
}

func (e *elem) attr(local string) string {
	for _, a := range e.Attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func parse(b []byte) (*elem, error) {
	var e elem
	if err := xml.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

var prefixes = map[string]string{
	davxml.NSDAV: "D", davxml.NSCalDAV: "C", davxml.NSCardDAV: "CR", davxml.NSCS: "CS", davxml.NSApple: "ICAL",
}

const rootNS = ` xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:CR="urn:ietf:params:xml:ns:carddav" xmlns:CS="http://calendarserver.org/ns/" xmlns:ICAL="http://apple.com/ns/ical/"`

// open and close write a property element; unknown namespaces get a
// default xmlns on the element itself.
func open(b *strings.Builder, n xml.Name) {
	if p, ok := prefixes[n.Space]; ok {
		b.WriteString("<" + p + ":" + n.Local + ">")
		return
	}
	b.WriteString("<" + n.Local + ` xmlns="` + davxml.EscapeAttr(n.Space) + `">`)
}

func closeTag(b *strings.Builder, n xml.Name) {
	if p, ok := prefixes[n.Space]; ok {
		b.WriteString("</" + p + ":" + n.Local + ">")
		return
	}
	b.WriteString("</" + n.Local + ">")
}

func empty(b *strings.Builder, n xml.Name) {
	if p, ok := prefixes[n.Space]; ok {
		b.WriteString("<" + p + ":" + n.Local + "/>")
		return
	}
	b.WriteString("<" + n.Local + ` xmlns="` + davxml.EscapeAttr(n.Space) + `"/>`)
}

func statusLine(code int) string {
	return fmt.Sprintf("HTTP/1.1 %d %s", code, statusText(code))
}

func statusText(code int) string {
	switch code {
	case 200:
		return "OK"
	case 404:
		return "Not Found"
	case 403:
		return "Forbidden"
	case 409:
		return "Conflict"
	case 423:
		return "Locked"
	case 424:
		return "Failed Dependency"
	case 507:
		return "Insufficient Storage"
	}
	return "Status"
}

func dav(local string) xml.Name { return xml.Name{Space: davxml.NSDAV, Local: local} }
func cal(local string) xml.Name { return xml.Name{Space: davxml.NSCalDAV, Local: local} }
func card(local string) xml.Name {
	return xml.Name{Space: davxml.NSCardDAV, Local: local}
}
