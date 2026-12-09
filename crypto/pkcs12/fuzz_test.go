package pkcs12

import (
	"os"
	"testing"
)

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x30, 0x03, 0x02, 0x01, 0x03})
	for _, name := range []string{"modern.p12", "legacy.p12", "empty.p12", "nomac.p12"} {
		if b, err := os.ReadFile("testdata/" + name); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Decode(b, "")
		Decode(b, "password")
		DecodeChainWith(b, "", &DecodeOptions{AllowNoMAC: true, MaxTotalIterations: 100_000})
	})
}
