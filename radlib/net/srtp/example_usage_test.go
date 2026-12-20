package srtp_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/srtp"
)

// RTCP is protected by its own Context methods, with the same keys.
func ExampleContext_EncryptRTCP() {
	profile := srtp.AEAD_AES_128_GCM
	key := make([]byte, profile.KeyLen())
	salt := make([]byte, profile.SaltLen())
	sender, _ := srtp.NewContext(profile, key, salt)
	receiver, _ := srtp.NewContext(profile, key, salt)

	// A minimal RTCP receiver report: version 2, PT 201, length 1, SSRC 1.
	rtcp := []byte{0x80, 201, 0, 1, 0, 0, 0, 1}
	wire, _ := sender.EncryptRTCP(nil, rtcp)
	plain, err := receiver.DecryptRTCP(nil, wire)
	fmt.Println(bytes.Equal(plain, rtcp), err)
	// Output: true <nil>
}
