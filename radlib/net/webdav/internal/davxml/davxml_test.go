package davxml

import (
	"encoding/xml"
	"testing"
)

func TestWriter(t *testing.T) {
	var w Writer
	w.Start(DAV("propfind"))
	w.Start(DAV("prop"))
	w.Empty(xml.Name{Space: NSCalDAV, Local: "calendar-data"}, "content-type", `text/calendar"`)
	w.Empty(xml.Name{Space: "urn:a", Local: "x"})
	w.Empty(xml.Name{Space: "urn:b", Local: "y"})
	w.Empty(xml.Name{Space: "urn:a", Local: "z"})
	w.Elem(xml.Name{Space: NSApple, Local: "calendar-color"}, "a<b&c\x01\xff")
	w.End()
	w.End()
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:ICAL="http://apple.com/ns/ical/" xmlns:x0="urn:a" xmlns:x1="urn:b"><D:prop><C:calendar-data content-type="text/calendar&quot;"/><x0:x/><x1:y/><x0:z/><ICAL:calendar-color>a&lt;b&amp;c` + "\uFFFD\uFFFD" + `</ICAL:calendar-color></D:prop></D:propfind>`
	if got := string(w.Bytes()); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	var v any
	if err := xml.Unmarshal(w.Bytes(), &v); err != nil {
		t.Error(err)
	}
}
