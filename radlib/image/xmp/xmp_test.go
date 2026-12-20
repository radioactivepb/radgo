package xmp

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T, name string) *Packet {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExiftoolPacket(t *testing.T) {
	p := load(t, "exiftool.xmp")
	check := func(got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check(p.Text(NsDC, "title"), "Sunset over the bay")
	check(p.LangAlt(NsDC, "title"), map[string]string{"x-default": "Sunset over the bay", "de": "Sonnenuntergang", "fr": "Coucher de soleil"})
	check(p.Text(NsDC, "description"), "A long <description> & more")
	check(p.Strings(NsDC, "subject"), []string{"sunset", "bay", "Ünïcödé"})
	check(p.Strings(NsDC, "creator"), []string{"Jane Doe", "John Roe"})
	check(p.Get(NsDC, "creator").Kind, Seq)
	check(p.Text(NsXMP, "Rating"), "4")
	check(p.Text(NsPhotoshop, "City"), "Duluth")
	check(p.Strings(NsLightroom, "hierarchicalSubject"), []string{"Places|USA|Duluth", "Nature|Sunset"})
	ci := p.Get(NsIPTCCore, "CreatorContactInfo")
	check(ci.Kind, Struct)
	check(ci.Field(NsIPTCCore, "CiEmailWork").Text, "jane@example.com")
	regions := p.Get(NsMWGRegions, "Regions")
	if regions == nil {
		t.Fatal("no mwg-rs:Regions")
	}
	list := regions.Field(NsMWGRegions, "RegionList")
	check(len(list.Items), 2)
	check(list.Items[1].Field(NsMWGRegions, "Name").Text, "John")
	area := list.Items[0].Field(NsMWGRegions, "Area")
	if area == nil || len(area.Fields) != 5 {
		t.Errorf("area %+v", area)
	}
}

func TestAdobePacket(t *testing.T) {
	p := load(t, "adobe.xmp")
	if got := p.Text(NsXMP, "CreatorTool"); got != "Adobe Photoshop 26.0 (Macintosh)" {
		t.Errorf("attribute property: %q", got)
	}
	if got := p.LangAlt(NsDC, "title")["ja"]; got != "橋" {
		t.Errorf("ja title %q", got)
	}
	flash := p.Get(NsExif, "Flash")
	if flash.Kind != Struct || flash.Field(NsExif, "Mode").Text != "2" {
		t.Errorf("attribute struct: %+v", flash)
	}
	hist := p.Get(NsXMPMM, "History")
	const stEvt = "http://ns.adobe.com/xap/1.0/sType/ResourceEvent#"
	if len(hist.Items) != 2 || hist.Items[0].Field(stEvt, "action").Text != "created" || hist.Items[1].Field(stEvt, "changed").Text != "/" {
		t.Errorf("history %+v", hist)
	}
	lic := p.Get("http://example.com/ns/", "license")
	if !lic.IsURI || lic.Text != "https://creativecommons.org/licenses/by/4.0/" {
		t.Errorf("resource %+v", lic)
	}
	q := p.Get("http://example.com/ns/", "qualified")
	if q.Kind != Simple || q.Text != "42" || len(q.Qualifiers) != 1 || q.Qualifiers[0].Value.Text != "mm" {
		t.Errorf("rdf:value %+v", q)
	}
	n := p.Get("http://example.com/ns/", "nested")
	if len(n.Items) != 1 || n.Items[0].Kind != Bag || len(n.Items[0].Items) != 2 {
		t.Errorf("nested arrays %+v", n)
	}
	if p.Prefixes[stEvt] != "stEvt" {
		t.Errorf("prefixes %v", p.Prefixes)
	}
}

// TestRoundTrip checks Marshal output parses back to the same packet,
// and, when exiftool is installed, that exiftool reads the same metadata
// from the original and from Marshal's output.
func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"exiftool.xmp", "adobe.xmp"} {
		p := load(t, name)
		out := p.Marshal()
		q, err := Parse(out)
		if err != nil {
			t.Fatalf("%s: reparse: %v\n%s", name, err, out)
		}
		q.Prefixes, p.Prefixes = nil, nil
		if !reflect.DeepEqual(p, q) {
			t.Errorf("%s: round trip differs\n%s", name, out)
		}
		if _, err := exec.LookPath("exiftool"); err != nil {
			continue
		}
		dir := t.TempDir()
		mine := filepath.Join(dir, "mine.xmp")
		os.WriteFile(mine, out, 0o644)
		read := func(path string) any {
			b, err := exec.Command("exiftool", "-j", "-struct", "-XMP:all", "-x", "XMPToolkit", path).Output()
			if err != nil {
				t.Fatalf("exiftool %s: %v", path, err)
			}
			var v []map[string]any
			json.Unmarshal(b, &v)
			for _, m := range v {
				delete(m, "SourceFile")
			}
			return v
		}
		if a, b := read("testdata/"+name), read(mine); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: exiftool reads differently:\n%v\n%v", name, a, b)
		}
	}
}

func TestBuild(t *testing.T) {
	p := &Packet{}
	p.Set(NsDC, "title", LangAltValue("Hello & <bye>"))
	p.Set(NsDC, "subject", ArrayValue(Bag, "a", "b"))
	p.Set(NsXMP, "Rating", SimpleValue("3"))
	p.Set("http://example.com/x/", "custom", SimpleValue("v"))
	p.Set(NsXMP, "Rating", SimpleValue("4"))
	if !p.Delete(NsDC, "subject") || p.Delete(NsDC, "subject") {
		t.Error("Delete")
	}
	out := p.Marshal()
	q, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if q.Text(NsDC, "title") != "Hello & <bye>" || q.Text(NsXMP, "Rating") != "4" || q.Text("http://example.com/x/", "custom") != "v" || q.Get(NsDC, "subject") != nil {
		t.Errorf("built packet:\n%s", out)
	}
	if !bytes.Contains(out, []byte(`xmlns:ns1="http://example.com/x/"`)) {
		t.Errorf("unknown namespace prefix:\n%s", out)
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"", "not xml", "<a><b/></a>", "<rdf:RDF xmlns:rdf='" + NsRDF + "'><rdf:Description>"} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("%q: no error", s)
		}
	}
	deep := "<rdf:RDF xmlns:rdf='" + NsRDF + "' xmlns:a='a:'><rdf:Description><a:p>" +
		strings.Repeat("<rdf:Bag><rdf:li>", 200) + strings.Repeat("</rdf:li></rdf:Bag>", 200) + "</a:p></rdf:Description></rdf:RDF>"
	if _, err := Parse([]byte(deep)); err == nil {
		t.Error("deep nesting accepted")
	}
}

func FuzzParse(f *testing.F) {
	for _, n := range []string{"exiftool.xmp", "adobe.xmp"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Parse(b)
		if err != nil {
			return
		}
		q, err := Parse(p.Marshal())
		if err != nil {
			t.Fatalf("Marshal output does not parse: %v\n%s", err, p.Marshal())
		}
		if len(q.Properties) != len(p.Properties) {
			t.Fatalf("round trip lost properties")
		}
	})
}
