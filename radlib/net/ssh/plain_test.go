package ssh

import (
	"bytes"
	"testing"
)

// TestPlainCipherEmptyPayload checks that the null cipher reads back the
// empty payload it writes. RFC 4253 section 6 sets payload length to
// packet_length - padding_length - 1, which may be zero; readPacket
// rejected it as invalid padding while the other ciphers accepted it.
func TestPlainCipherEmptyPayload(t *testing.T) {
	for _, payload := range [][]byte{{}, {1}, bytes.Repeat([]byte{7}, 37)} {
		var buf bytes.Buffer
		if err := (plainCipher{}).writePacket(0, &buf, payload); err != nil {
			t.Fatal(err)
		}
		got, err := (plainCipher{}).readPacket(0, &buf)
		if err != nil || !bytes.Equal(got, payload) {
			t.Errorf("payload %d bytes: got %d bytes, %v", len(payload), len(got), err)
		}
	}
	// Padding past the packet is still refused.
	bad := []byte{0, 0, 0, 8, 8, 0, 0, 0, 0, 0, 0, 0}
	if _, err := (plainCipher{}).readPacket(0, bytes.NewReader(bad)); err == nil {
		t.Error("padding longer than the packet accepted")
	}
}
