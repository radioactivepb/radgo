package opc

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

// Regression tests for the 0.7 bug hunt.

func ampZip(t *testing.T, names []string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range names {
		w, err := z.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Entries that share their data make a small file into one of any size.
func TestOverlappingEntries(t *testing.T) {
	b := ampZip(t, []string{"a.xml", "b.xml"}, []byte("<a/>"))
	if _, err := NewReader(bytes.NewReader(b), int64(len(b)), 0); err != nil {
		t.Fatal(err)
	}
	// Point the second directory record at the first entry.
	sig := []byte("PK\x01\x02")
	second := bytes.LastIndex(b, sig)
	binary.LittleEndian.PutUint32(b[second+42:], 0)
	if _, err := NewReader(bytes.NewReader(b), int64(len(b)), 0); !errors.Is(err, ErrFormat) {
		t.Errorf("two entries over one: %v, want ErrFormat", err)
	}
}

func TestLongTargetsAndTypes(t *testing.T) {
	long := strings.Repeat("a", 4000)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range map[string]string{
		"[Content_Types].xml": `<Types><Default Extension="png" ContentType="` + long + `"/></Types>`,
		"_rels/.rels": `<Relationships><Relationship Id="a" Type="x" Target="` + long + `"/>` +
			`<Relationship Id="b" Type="x" Target="b.xml"/>` +
			`<Relationship Id="c" Type="x" TargetMode="External" Target="http://e/` + long + `"/></Relationships>`,
		"p.png": "",
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(data))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()), 0)
	if err != nil {
		t.Fatal(err)
	}
	if ct := r.ContentType("p.png"); len(ct) > 255 {
		t.Errorf("content type of %d bytes", len(ct))
	}
	rels, err := r.Rels("")
	if err != nil {
		t.Fatal(err)
	}
	// An external target is a link and may be long.
	if len(rels) != 2 || rels[0].ID != "b" || rels[1].ID != "c" {
		t.Errorf("relationships: %d, want b and c", len(rels))
	}
}

func TestGuardXML(t *testing.T) {
	many := 1<<20 + 1
	for name, c := range map[string]struct {
		in string
		ok bool
	}{
		"attributes":      {`<a` + strings.Repeat(` b=""`, many) + `/>`, false},
		"then a tag":      {`<a` + strings.Repeat(` b=""`, many) + `/><c/>`, false},
		"white space":     {`<a` + strings.Repeat("\n", many) + `/>`, false},
		"in text":         {`<a b="1">` + strings.Repeat(" =", many) + `</a>`, true},
		"in a value":      {`<a b="` + strings.Repeat(" =>", many) + `"/>`, true},
		"in many tags":    {strings.Repeat(`<a b="1" c="2"/>`, many), true},
		"after other '":   {`<a b="'" c='"'>` + strings.Repeat(" ", many) + `</a>`, true},
		"in a comment":    {`<a><!-- ` + strings.Repeat(" =", many) + ` --></a>`, true},
		"in CDATA":        {`<a><![CDATA[` + strings.Repeat("\n", many) + `]]></a>`, true},
		"after a comment": {`<!-- "x --><a` + strings.Repeat(` b=""`, many) + `/>`, false},
		"after > in them": {`<a b=">"` + strings.Repeat(` c=""`, many) + `/>`, false},
	} {
		// bytes.Buffer gives all that is asked for in one Read.
		_, err := io.ReadAll(GuardXML(bytes.NewBufferString(c.in)))
		if c.ok && err != nil || !c.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNodeBudget(t *testing.T) {
	for _, c := range []struct {
		size int64
		want int
	}{{-1, 1 << 19}, {0, 1 << 19}, {16 << 10, 1<<19 + 32<<14}, {math.MaxInt64, math.MaxInt}} {
		if got := NodeBudget(c.size); got != c.want {
			t.Errorf("NodeBudget(%d) = %d, want %d", c.size, got, c.want)
		}
	}
}

// deflated builds a zip with the parts given.
func deflated(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// XML parts have one limit together on what they decompress to far past
// their compressed sizes.
func TestXMLPartsTotal(t *testing.T) {
	big := "<a>" + strings.Repeat(" ", 900<<10) + "</a>"
	data := deflated(t, map[string]string{"a.xml": big, "b.xml": big, "c.xml": "<c/>"})
	r, err := NewReader(bytes.NewReader(data), int64(len(data)), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 { // a part counts once
		if _, err := r.ReadXML("a.xml"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.OpenXML("b.xml"); !errors.Is(err, ErrBudget) || !errors.Is(err, ErrTooLarge) {
		t.Errorf("1.8 MiB from nothing with a limit of 1 MiB: %v", err)
	}
	for _, name := range []string{"a.xml", "c.xml"} {
		if _, err := r.ReadXML(name); err != nil {
			t.Error(name, err)
		}
	}
	if _, err := r.Read("b.xml"); err != nil {
		t.Error("a part not read as XML:", err)
	}
	// No limit, no total.
	if r, err = NewReader(bytes.NewReader(data), int64(len(data)), -1); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.xml", "b.xml"} {
		if _, err := r.ReadXML(name); err != nil {
			t.Error(name, err)
		}
	}
}

// A part read into values is refused for more tags than any package has.
func TestWholePartTags(t *testing.T) {
	data := deflated(t, map[string]string{
		"_rels/.rels": "<Relationships>" + strings.Repeat("<a/>", maxWholeTags) + "</Relationships>",
		"few.xml":     "<r>" + strings.Repeat("<a/>", 1000) + "</r>",
	})
	r, err := NewReader(bytes.NewReader(data), int64(len(data)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Rels(""); !errors.Is(err, ErrBudget) {
		t.Errorf("%d tags: %v", maxWholeTags+2, err)
	}
	if _, err := r.ReadXML("few.xml"); err != nil {
		t.Error(err)
	}
	if r, err = NewReader(bytes.NewReader(data), int64(len(data)), -1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Rels(""); err != nil {
		t.Error("no limit:", err)
	}
}

// A sheet or document with a million links reads, whatever their addresses
// hold.
func TestManyLinks(t *testing.T) {
	link := `<Relationship Id="rId" Type="hyperlink" Target="https://example.com/?a=1&amp;b=2&amp;c=3&amp;d=4" TargetMode="External"/>`
	data := deflated(t, map[string]string{"a.rels": "<Relationships>" + strings.Repeat(link, 1000000) + "</Relationships>"})
	// The file of real links, no two alike, is far larger.
	pad := append(make([]byte, 1<<20), data...)
	r, err := NewReader(bytes.NewReader(pad), int64(len(pad)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadXML("a.rels"); err != nil {
		t.Error(err)
	}
	attrs := "<a" + strings.Repeat(` a=""`, 1000) + "/>"
	data = deflated(t, map[string]string{"a.xml": "<r>" + strings.Repeat(attrs, 3*maxWholeTags/1000+1) + "</r>"})
	if r, err = NewReader(bytes.NewReader(data), int64(len(data)), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadXML("a.xml"); !errors.Is(err, ErrBudget) {
		t.Errorf("%d attributes: %v", 3*maxWholeTags, err)
	}
}
