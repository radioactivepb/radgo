package srtp_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/srtp"
)

// Protect an RTP packet on one side and recover it on the other. With
// DTLS-SRTP, take the master keys from the DTLS exporter via SplitKeys.
func Example() {
	profile := srtp.AEAD_AES_128_GCM
	key := make([]byte, profile.KeyLen())
	salt := make([]byte, profile.SaltLen())

	sender, _ := srtp.NewContext(profile, key, salt)
	receiver, _ := srtp.NewContext(profile, key, salt)

	rtp := []byte{0x80, 111, 0x00, 0x01, 0, 0, 0, 160, 0x12, 0x34, 0x56, 0x78, 'o', 'p', 'u', 's'}
	wire, _ := sender.EncryptRTP(nil, rtp)
	plain, err := receiver.DecryptRTP(nil, wire)
	fmt.Println(len(wire)-len(rtp), string(plain[12:]), err)

	_, err = receiver.DecryptRTP(nil, wire)
	fmt.Println(err)
	// Output:
	// 16 opus <nil>
	// srtp: replayed or too old packet
}
