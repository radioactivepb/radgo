package iptc

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"testing"
)

// app13 returns the payload of a JPEG file's APP13 segment.
func app13(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if b[i+1] == 0xED {
			return b[i+4 : i+2+n]
		}
		i += 2 + n
	}
	t.Fatal("no APP13")
	return nil
}

// The files were written by exiftool 12.76 (see the field values below).
func TestExiftool(t *testing.T) {
	iim, err := FromPhotoshop(app13(t, "utf8.jpg"))
	if err != nil || iim == nil {
		t.Fatal(err)
	}
	d, err := Parse(iim)
	if err != nil {
		t.Fatal(err)
	}
	if !d.UTF8() {
		t.Error("UTF8 not detected")
	}
	want := map[Tag]string{
		ObjectName: "Sunset", Byline: "Jane Doe", Caption: "Long caption", CopyrightNotice: "© 2026 Jane",
		City: "Duluth", CountryName: "USA", DateCreated: "20260704", TimeCreated: "201500-0500", Headline: "Headline",
	}
	for tag, w := range want {
		if got := d.Text(tag); got != w {
			t.Errorf("%v: %q, want %q", tag, got, w)
		}
	}
	if got := d.Texts(Keywords); !reflect.DeepEqual(got, []string{"sunset", "bay", "Ünïcödé"}) {
		t.Errorf("keywords %q", got)
	}

	iim, _ = FromPhotoshop(app13(t, "latin1.jpg"))
	d, err = Parse(iim)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Texts(Keywords); !reflect.DeepEqual(got, []string{"café"}) {
		t.Errorf("Latin-1 keywords %q", got)
	}
	// Setting a value converts the old Latin-1 values to UTF-8.
	d.Set(ObjectName, "Titel ü")
	d2, _ := Parse(d.Encode())
	if !d2.UTF8() || d2.Text(ObjectName) != "Titel ü" || d2.Texts(Keywords)[0] != "café" {
		t.Errorf("after Set: %+v", d2.DataSets)
	}
}

func TestRoundTrip(t *testing.T) {
	old := app13(t, "utf8.jpg")
	iim, _ := FromPhotoshop(old)
	d, _ := Parse(iim)
	d.Set(Keywords, "a", "b")
	d.Set(Writer, "W")
	long := bytes.Repeat([]byte("x"), 40000)
	d.DataSets = append(d.DataSets, DataSet{Tag: Tag{2, 202}, Data: long})
	app, err := ToPhotoshop(old, d.Encode())
	if err != nil {
		t.Fatal(err)
	}
	iim2, err := FromPhotoshop(app)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := Parse(iim2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d2.Texts(Keywords), []string{"a", "b"}) || d2.Text(Writer) != "W" || d2.Text(ObjectName) != "Sunset" {
		t.Errorf("round trip: %v", d2.DataSets)
	}
	if !bytes.Equal(d2.DataSets[len(d2.DataSets)-1].Data, long) {
		t.Error("extended-length data set lost")
	}
	rs, _ := ParseResources(app)
	for _, r := range rs {
		if r.ID == ResourceMD5 {
			t.Error("stale IPTC digest kept")
		}
	}
	// Removing.
	app, _ = ToPhotoshop(app, nil)
	if iim, _ := FromPhotoshop(app); iim != nil {
		t.Error("IPTC not removed")
	}
}

func TestErrors(t *testing.T) {
	for _, b := range [][]byte{{0x1C, 2}, {0x1C, 2, 5, 0, 9, 'a'}, {0x1C, 2, 5, 0x80, 0}, {7}} {
		if _, err := Parse(b); err == nil {
			t.Errorf("%x: no error", b)
		}
	}
	if d, err := Parse([]byte{0x1C, 2, 5, 0, 1, 'a', 0, 0}); err != nil || d.Text(ObjectName) != "a" {
		t.Errorf("padding: %v %v", d, err)
	}
	if _, err := ParseResources([]byte("8BIM\x04\x04\x00\x00\xff\xff\xff\xff")); err == nil {
		t.Error("oversized resource accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte{0x1C, 2, 5, 0, 1, 'a'})
	f.Add([]byte("Photoshop 3.0\x008BIM\x04\x04\x00\x00\x00\x00\x00\x06\x1c\x02\x05\x00\x01a"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if d, err := Parse(b); err == nil {
			d2, err := Parse(d.Encode())
			if err != nil || len(d2.DataSets) != len(d.DataSets) {
				t.Fatalf("re-encode: %v", err)
			}
			d.Set(Keywords, "k")
			d.Text(ObjectName)
		}
		if rs, err := ParseResources(b); err == nil {
			rs2, err := ParseResources(EncodeResources(rs))
			if err != nil || len(rs2) != len(rs) {
				t.Fatalf("resources re-encode: %v", err)
			}
		}
	})
}
