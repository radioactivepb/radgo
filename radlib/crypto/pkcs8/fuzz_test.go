package pkcs8

import "testing"

func FuzzDecryptPKCS8(f *testing.F) {
	f.Add([]byte{0x30, 0x03, 0x02, 0x01, 0x03})
	f.Fuzz(func(t *testing.T, b []byte) {
		DecryptPKCS8(b, []byte("password"))
	})
}
