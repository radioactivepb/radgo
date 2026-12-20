package pkcs12

import "testing"

// The seeds are built small on purpose: the real files in testdata (1-3 KB)
// make the fuzzer spend its whole run minimizing them.
func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x30, 0x03, 0x02, 0x01, 0x03})
	pb, _ := smallPFX(f, "", 1, 1)
	f.Add(pb.bytes(f, 1))
	f.Add(pb.bytesNoMAC(f))
	enc := &pfxBuilder{}
	enc.addEncrypted(f, 1)
	f.Add(enc.bytes(f, 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		Decode(b, "")
		Decode(b, "password")
		DecodeChain(b, "password")
		DecodeChainWith(b, "", &DecodeOptions{AllowNoMAC: true, MaxTotalIterations: 100_000})
	})
}
