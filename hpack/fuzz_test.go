package hpack

import "testing"

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x82, 0x86, 0x84, 0x41, 0x8c, 0xf1, 0xe3, 0xc2, 0xe5, 0xf2, 0x3a, 0x6b, 0xa0, 0xab, 0x90, 0xf4, 0xff})
	f.Add([]byte{0x40, 0x0a, 'c', 'u', 's', 't', 'o', 'm', '-', 'k', 'e', 'y', 0x0d, 'c', 'u', 's', 't', 'o', 'm', '-', 'h', 'e', 'a', 'd', 'e', 'r'})
	f.Add([]byte{0x3f, 0xe1, 0x1f})
	f.Fuzz(func(t *testing.T, b []byte) {
		d := NewDecoder(4096)
		d.MaxString = 1 << 16
		d.Decode(b)
		d.Decode(b)
		if s, err := HuffmanDecode(b); err == nil {
			// Whatever decodes must encode back to something that decodes
			// to the same string.
			s2, err := HuffmanDecode(AppendHuffman(nil, s))
			if err != nil || s2 != s {
				t.Fatalf("Huffman round trip: %q -> %q, %v", s, s2, err)
			}
		}
	})
}

func FuzzHuffmanRoundTrip(f *testing.F) {
	f.Add("www.example.com")
	f.Add("\x00\xff\x80")
	f.Fuzz(func(t *testing.T, s string) {
		enc := AppendHuffman(nil, s)
		if len(enc) != HuffmanEncodedLen(s) {
			t.Fatalf("HuffmanEncodedLen = %d, encoded %d bytes", HuffmanEncodedLen(s), len(enc))
		}
		got, err := HuffmanDecode(enc)
		if err != nil || got != s {
			t.Fatalf("round trip of %q = %q, %v", s, got, err)
		}
	})
}
