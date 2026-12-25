package opc

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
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
