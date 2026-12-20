package qpack

import "testing"

func FuzzDecodeFieldSection(f *testing.F) {
	f.Add(AppendFieldSection(nil, []HeaderField{{Name: ":method", Value: "GET"}, {Name: "x-custom", Value: "v"}}))
	f.Add([]byte{0, 0, 0xc0})
	f.Fuzz(func(t *testing.T, b []byte) {
		DecodeFieldSection(b, 1<<16)
	})
}
