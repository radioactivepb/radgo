package hpack

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestHuffmanRFC(t *testing.T) {
	got := hex.EncodeToString(AppendHuffman(nil, "www.example.com"))
	if got != "f1e3c2e5f23a6ba0ab90f4ff" {
		t.Fatal(got)
	}
	b, _ := hex.DecodeString("f1e3c2e5f23a6ba0ab90f4ff")
	s, err := HuffmanDecode(b)
	if err != nil || s != "www.example.com" {
		t.Fatal(s, err)
	}
}

// RFC 7541 C.4: requests with Huffman coding, sharing a dynamic table.
func TestDecodeRFC(t *testing.T) {
	d := NewDecoder(4096)
	blocks := []string{
		"828684418cf1e3c2e5f23a6ba0ab90f4ff",
		"828684be5886a8eb10649cbf",
		"828785bf408825a849e95ba97d7f8925a849e95bb8e8b4bf",
	}
	want := [][]HeaderField{
		{{":method", "GET"}, {":scheme", "http"}, {":path", "/"}, {":authority", "www.example.com"}},
		{{":method", "GET"}, {":scheme", "http"}, {":path", "/"}, {":authority", "www.example.com"}, {"cache-control", "no-cache"}},
		{{":method", "GET"}, {":scheme", "https"}, {":path", "/index.html"}, {":authority", "www.example.com"}, {"custom-key", "custom-value"}},
	}
	for i, h := range blocks {
		b, _ := hex.DecodeString(h)
		got, err := d.Decode(b)
		if err != nil {
			t.Fatal(i, err)
		}
		if len(got) != len(want[i]) {
			t.Fatal(i, got)
		}
		for j := range got {
			if got[j] != want[i][j] {
				t.Fatal(i, j, got[j])
			}
		}
	}
	if d.size != 164 {
		t.Fatal("table size", d.size)
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	e := NewEncoder()
	fields := []HeaderField{{":method", "GET"}, {":path", "/x?y=1"}, {"user-agent", "gurl/1"}, {"x-Custom", "Wert ü"}, {"accept", "*/*"}}
	var b []byte
	for _, f := range fields {
		b = e.AppendField(b, f, f.Name == "user-agent")
	}
	got, err := NewDecoder(4096).Decode(b)
	if err != nil || len(got) != len(fields) {
		t.Fatal(got, err)
	}
	for i := range got {
		if got[i] != fields[i] {
			t.Fatal(got[i])
		}
	}
}

func TestMaxListSize(t *testing.T) {
	// One literal with incremental indexing, then many references to it.
	e := NewEncoder()
	blk := e.AppendField(nil, HeaderField{Name: "x-big", Value: strings.Repeat("v", 1000)}, false)
	blk[0] |= 0x40 // literal with incremental indexing, new name
	blk = append([]byte{}, blk...)
	for i := 0; i < 100; i++ {
		blk = append(blk, 0x80|62) // first dynamic entry
	}
	d := NewDecoder(4096)
	d.MaxListSize = 10000
	fields, err := d.Decode(blk)
	if err != ErrListTooLarge {
		t.Fatalf("got %v", err)
	}
	if len(fields) != 9 {
		t.Fatalf("kept %d fields", len(fields))
	}
	// The table stayed in sync.
	if f, err := d.Decode([]byte{0x80 | 62}); err != nil || len(f) != 1 || f[0].Name != "x-big" {
		t.Fatalf("%v %v", f, err)
	}
}
