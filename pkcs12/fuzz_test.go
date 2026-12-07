package pkcs12

import "testing"

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x30, 0x03, 0x02, 0x01, 0x03})
	f.Fuzz(func(t *testing.T, b []byte) {
		Decode(b, "")
		Decode(b, "password")
	})
}
