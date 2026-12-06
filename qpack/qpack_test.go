package qpack

import (
	"reflect"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	in := []HeaderField{
		{Name: ":method", Value: "GET"},
		{Name: ":scheme", Value: "https"},
		{Name: ":authority", Value: "example.com"},
		{Name: ":path", Value: "/a/b?c=d"},
		{Name: "user-agent", Value: "gurl/2.0"},
		{Name: "accept", Value: "*/*"},
		{Name: "x-custom", Value: "Some Value"},
		{Name: "x-empty", Value: ""},
	}
	enc := AppendFieldSection(nil, in)
	out, err := DecodeFieldSection(enc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("got %v", out)
	}
}

func TestDecodeRFCExample(t *testing.T) {
	// RFC 9204 B.1: literal field line with name reference, ":path: /index.html".
	enc := []byte{0x00, 0x00, 0x51, 0x0b, 0x2f, 0x69, 0x6e, 0x64, 0x65, 0x78, 0x2e, 0x68, 0x74, 0x6d, 0x6c}
	out, err := DecodeFieldSection(enc, 0)
	if err != nil || len(out) != 1 || out[0].Name != ":path" || out[0].Value != "/index.html" {
		t.Fatalf("got %v %v", out, err)
	}
	if _, err := DecodeFieldSection([]byte{0x02, 0x00, 0x80}, 0); err != ErrDynamicTable {
		t.Fatalf("dynamic reference accepted: %v", err)
	}
}
