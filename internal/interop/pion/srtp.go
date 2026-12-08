package main

import (
	"encoding/hex"
	"encoding/json"
	"os"

	"github.com/pion/srtp/v3"
)

type srtpVector struct {
	Profile    uint16   `json:"profile"`
	Key        string   `json:"key"`
	Salt       string   `json:"salt"`
	RTP        []string `json:"rtp"`
	SRTP       []string `json:"srtp"`
	RTCP       []string `json:"rtcp"`
	SRTCP      []string `json:"srtcp"`
}

// srtpVectors prints Pion-encrypted RTP and RTCP packets as JSON for
// radlib-go's net/srtp tests.
func srtpVectors(args []string) error {
	profiles := []srtp.ProtectionProfile{
		srtp.ProtectionProfileAes128CmHmacSha1_80, srtp.ProtectionProfileAes128CmHmacSha1_32,
		srtp.ProtectionProfileAeadAes128Gcm, srtp.ProtectionProfileAeadAes256Gcm,
	}
	var out []srtpVector
	for _, p := range profiles {
		kl, _ := p.KeyLen()
		sl, _ := p.SaltLen()
		key := make([]byte, kl)
		salt := make([]byte, sl)
		for i := range key {
			key[i] = byte(i*7 + 1)
		}
		for i := range salt {
			salt[i] = byte(0xa0 + i)
		}
		ctx, err := srtp.CreateContext(key, salt, p)
		if err != nil {
			return err
		}
		v := srtpVector{Profile: uint16(p), Key: hex.EncodeToString(key), Salt: hex.EncodeToString(salt)}
		// Sequence numbers crossing a wrap, with CSRCs and an extension.
		seqs := []uint16{65530, 65533, 65535, 0, 3, 1000}
		for i, seq := range seqs {
			pkt := []byte{0x80, 0x60, byte(seq >> 8), byte(seq), 0, 0, 0x10, byte(i), 0xde, 0xad, 0xbe, 0xef}
			if i%2 == 1 {
				// one CSRC plus a one-byte header extension
				pkt[0] = 0x91
				pkt = append(pkt, 1, 2, 3, 4, 0xbe, 0xde, 0, 1, 0x10, 0xaa, 0, 0)
			}
			for j := 0; j < 20+i*13; j++ {
				pkt = append(pkt, byte(j*31+i))
			}
			enc, err := ctx.EncryptRTP(nil, pkt, nil)
			if err != nil {
				return err
			}
			v.RTP = append(v.RTP, hex.EncodeToString(pkt))
			v.SRTP = append(v.SRTP, hex.EncodeToString(enc))
		}
		for i := 0; i < 3; i++ {
			// Receiver report with one report block.
			pkt := []byte{0x81, 201, 0, 7, 0xca, 0xfe, 0xba, 0xbe}
			for j := 0; j < 24; j++ {
				pkt = append(pkt, byte(j+i))
			}
			enc, err := ctx.EncryptRTCP(nil, pkt, nil)
			if err != nil {
				return err
			}
			v.RTCP = append(v.RTCP, hex.EncodeToString(pkt))
			v.SRTCP = append(v.SRTCP, hex.EncodeToString(enc))
		}
		out = append(out, v)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", " ")
	return e.Encode(out)
}
