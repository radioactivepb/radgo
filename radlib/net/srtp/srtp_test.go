package srtp

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// RFC 3711 appendix B.3.
func TestKeyDerivation(t *testing.T) {
	mk := unhex("E1F97A0D3E018BE0D64FA32C06DE4139")
	ms := unhex("0EC675AD498AFEEBB6960B3AABE6")
	b, _ := aes.NewCipher(mk)
	if got := deriveKey(b, ms, labelRTPEnc, 16); !bytes.Equal(got, unhex("C61E7A93744F39EE10734AFE3FF7A087")) {
		t.Fatalf("cipher key %x", got)
	}
	if got := deriveKey(b, ms, labelRTPSalt, 14); !bytes.Equal(got, unhex("30CBBC08863D8C85D49DB34A9AE1")) {
		t.Fatalf("salt %x", got)
	}
	if got := deriveKey(b, ms, labelRTPAuth, 20); !bytes.Equal(got, unhex("CEBE321F6FF7716B6FD4AB49AF256A156D38BAA4")) {
		t.Fatalf("auth key %x", got)
	}
}

// RFC 3711 appendix B.2: AES-CM keystream.
func TestAESCM(t *testing.T) {
	key := unhex("2B7E151628AED2A6ABF7158809CF4F3C")
	salt := unhex("F0F1F2F3F4F5F6F7F8F9FAFBFCFD")
	b, _ := aes.NewCipher(key)
	ks := make([]byte, 48)
	cipher.NewCTR(b, ctrIV(salt, 0, 0)).XORKeyStream(ks, ks)
	want := unhex("E03EAD0935C95E80E166B16DD92B4EB4D23513162B02D0F72A43A2FE4A5F97AB41E95B3BB0A2E8DD477901E4FCA894C0")
	if !bytes.Equal(ks, want) {
		t.Fatalf("keystream %x", ks)
	}
}

type vector struct {
	Profile uint16   `json:"profile"`
	Key     string   `json:"key"`
	Salt    string   `json:"salt"`
	RTP     []string `json:"rtp"`
	SRTP    []string `json:"srtp"`
	RTCP    []string `json:"rtcp"`
	SRTCP   []string `json:"srtcp"`
}

// testdata/pion-vectors.json was produced by Pion srtp v3
// (internal/interop/pion: pionpeer srtp-vectors). The packets cross a
// sequence number wrap and include CSRCs and header extensions.
func TestPionVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/pion-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []vector
	if err := json.Unmarshal(data, &vs); err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		p := Profile(v.Profile)
		t.Run(p.String(), func(t *testing.T) {
			enc, err := NewContext(p, unhex(v.Key), unhex(v.Salt))
			if err != nil {
				t.Fatal(err)
			}
			dec, _ := NewContext(p, unhex(v.Key), unhex(v.Salt))
			for i := range v.RTP {
				got, err := enc.EncryptRTP(nil, unhex(v.RTP[i]))
				if err != nil {
					t.Fatal(err)
				}
				if hex.EncodeToString(got) != v.SRTP[i] {
					t.Fatalf("rtp %d:\n got %x\nwant %s", i, got, v.SRTP[i])
				}
				pt, err := dec.DecryptRTP(nil, unhex(v.SRTP[i]))
				if err != nil {
					t.Fatalf("decrypt rtp %d: %v", i, err)
				}
				if hex.EncodeToString(pt) != v.RTP[i] {
					t.Fatalf("decrypt rtp %d mismatch", i)
				}
			}
			for i := range v.RTCP {
				got, err := enc.EncryptRTCP(nil, unhex(v.RTCP[i]))
				if err != nil {
					t.Fatal(err)
				}
				if hex.EncodeToString(got) != v.SRTCP[i] {
					t.Fatalf("rtcp %d:\n got %x\nwant %s", i, got, v.SRTCP[i])
				}
				pt, err := dec.DecryptRTCP(nil, unhex(v.SRTCP[i]))
				if err != nil || hex.EncodeToString(pt) != v.RTCP[i] {
					t.Fatalf("decrypt rtcp %d: %v", i, err)
				}
			}
			if dec.ROC(0xdeadbeef) != 1 {
				t.Fatalf("roc %d", dec.ROC(0xdeadbeef))
			}
		})
	}
}

func rtpPacket(seq uint16, payload string) []byte {
	p := []byte{0x80, 96, byte(seq >> 8), byte(seq), 0, 0, 0, 1, 1, 2, 3, 4}
	return append(p, payload...)
}

func TestReplayAndTamper(t *testing.T) {
	for _, p := range []Profile{AES128_CM_HMAC_SHA1_80, AES128_CM_HMAC_SHA1_32, AEAD_AES_128_GCM, AEAD_AES_256_GCM} {
		key, salt := make([]byte, p.KeyLen()), make([]byte, p.SaltLen())
		enc, _ := NewContext(p, key, salt)
		dec, _ := NewContext(p, key, salt)
		w1, _ := enc.EncryptRTP(nil, rtpPacket(10, "hello"))
		w2, _ := enc.EncryptRTP(nil, rtpPacket(11, "world"))
		if _, err := dec.DecryptRTP(nil, w2); err != nil {
			t.Fatal(p, err)
		}
		if _, err := dec.DecryptRTP(nil, w1); err != nil {
			t.Fatal(p, "reordered packet:", err)
		}
		if _, err := dec.DecryptRTP(nil, w1); err != ErrReplay {
			t.Fatal(p, "replay:", err)
		}
		w3, _ := enc.EncryptRTP(nil, rtpPacket(12, "xyz"))
		w3[len(w3)-1] ^= 1
		if _, err := dec.DecryptRTP(nil, w3); err != ErrAuth {
			t.Fatal(p, "tamper:", err)
		}
		// The forged packet must not advance state: the genuine one still
		// decrypts.
		w3[len(w3)-1] ^= 1
		if _, err := dec.DecryptRTP(nil, w3); err != nil {
			t.Fatal(p, err)
		}
		// Too old for the window.
		for s := uint16(13); s < 13+200; s++ {
			w, _ := enc.EncryptRTP(nil, rtpPacket(s, "x"))
			dec.DecryptRTP(nil, w)
		}
		old, _ := NewContext(p, key, salt)
		wOld, _ := old.EncryptRTP(nil, rtpPacket(20, "x"))
		if _, err := dec.DecryptRTP(nil, wOld); err != ErrReplay {
			t.Fatal(p, "old packet:", err)
		}
		// RTCP replay and tamper.
		r1, _ := enc.EncryptRTCP(nil, []byte{0x80, 201, 0, 1, 0, 0, 0, 9})
		if _, err := dec.DecryptRTCP(nil, r1); err != nil {
			t.Fatal(p, err)
		}
		if _, err := dec.DecryptRTCP(nil, r1); err != ErrReplay {
			t.Fatal(p, "rtcp replay:", err)
		}
		r2, _ := enc.EncryptRTCP(nil, []byte{0x80, 201, 0, 1, 0, 0, 0, 9})
		r2[9] ^= 4
		if _, err := dec.DecryptRTCP(nil, r2); err != ErrAuth {
			t.Fatal(p, "rtcp tamper:", err)
		}
	}
}

func TestWindowShift(t *testing.T) {
	var w window
	w.init(128)
	for _, i := range []uint64{1, 70, 100, 130} {
		w.accept(i)
	}
	for _, i := range []uint64{70, 100, 130} {
		if w.check(i) {
			t.Fatal(i, "accepted twice")
		}
	}
	if w.check(1) {
		t.Fatal("1 outside window accepted")
	}
	for _, i := range []uint64{3, 69, 71, 129, 131} {
		if !w.check(i) {
			t.Fatal(i, "rejected")
		}
	}
}

func TestSplitKeys(t *testing.T) {
	p := AES128_CM_HMAC_SHA1_80
	ekm := make([]byte, KeyingMaterialLen(p))
	for i := range ekm {
		ekm[i] = byte(i)
	}
	ck, cs, sk, ss := SplitKeys(p, ekm, true)
	sk2, ss2, ck2, cs2 := SplitKeys(p, ekm, false)
	if !bytes.Equal(ck, ck2) || !bytes.Equal(sk, sk2) || !bytes.Equal(cs, cs2) || !bytes.Equal(ss, ss2) {
		t.Fatal("split mismatch")
	}
	if ck[0] != 0 || sk[0] != 16 || cs[0] != 32 || ss[0] != 46 {
		t.Fatal("layout")
	}
}

func FuzzDecrypt(f *testing.F) {
	f.Add([]byte{0x80, 96, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})
	f.Add([]byte{0x90, 96, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 0xbe, 0xde, 0xff, 0xff, 9, 9, 9})
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, p := range []Profile{AES128_CM_HMAC_SHA1_80, AEAD_AES_128_GCM} {
			c, _ := NewContext(p, make([]byte, p.KeyLen()), make([]byte, p.SaltLen()))
			c.DecryptRTP(nil, b)
			c.DecryptRTCP(nil, b)
		}
	})
}

func BenchmarkEncryptRTP(b *testing.B) {
	for _, p := range []Profile{AES128_CM_HMAC_SHA1_80, AEAD_AES_128_GCM} {
		b.Run(p.String(), func(b *testing.B) {
			c, _ := NewContext(p, make([]byte, p.KeyLen()), make([]byte, p.SaltLen()))
			pkt := rtpPacket(0, string(make([]byte, 1100)))
			buf := make([]byte, 0, 1500)
			b.SetBytes(int64(len(pkt)))
			for i := 0; i < b.N; i++ {
				pkt[3] = byte(i)
				pkt[2] = byte(i >> 8)
				c.EncryptRTP(buf[:0], pkt)
			}
		})
	}
}

// Packets that fail authentication must not leave per-SSRC state behind:
// anyone can send them, each with a new SSRC.
func TestForgedSSRCsKeepNoState(t *testing.T) {
	for _, p := range []Profile{AES128_CM_HMAC_SHA1_80, AEAD_AES_128_GCM} {
		c, err := NewContext(p, make([]byte, p.KeyLen()), make([]byte, p.SaltLen()))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 1000; i++ {
			pkt := make([]byte, 60)
			pkt[0] = 0x80
			binary.BigEndian.PutUint32(pkt[8:], uint32(i))
			if _, err := c.DecryptRTP(nil, pkt); err != ErrAuth {
				t.Fatalf("rtp: %v", err)
			}
			rtcp := make([]byte, 60)
			rtcp[0], rtcp[1] = 0x80, 200
			binary.BigEndian.PutUint32(rtcp[4:], uint32(i))
			if _, err := c.DecryptRTCP(nil, rtcp); err != ErrAuth {
				t.Fatalf("rtcp: %v", err)
			}
			c.ROC(uint32(i) + 5000)
		}
		if len(c.streams) != 0 || len(c.rtcpReplay) != 0 {
			t.Fatalf("%v: %d RTP and %d RTCP states kept for forged packets", p, len(c.streams), len(c.rtcpReplay))
		}
	}
}

// Encrypting two packets under one index would reuse the keystream (and
// with GCM the nonce), so the sender refuses.
func TestEncryptRefusesIndexReuse(t *testing.T) {
	for _, p := range []Profile{AES128_CM_HMAC_SHA1_80, AEAD_AES_128_GCM} {
		c, _ := NewContext(p, make([]byte, p.KeyLen()), make([]byte, p.SaltLen()))
		if _, err := c.EncryptRTP(nil, rtpPacket(7, "one")); err != nil {
			t.Fatal(err)
		}
		if _, err := c.EncryptRTP(nil, rtpPacket(7, "two")); err != ErrReplay {
			t.Fatalf("%v: second packet with the same sequence number: %v", p, err)
		}
		// Reordered sends inside the window are still fine.
		if _, err := c.EncryptRTP(nil, rtpPacket(9, "x")); err != nil {
			t.Fatal(err)
		}
		if _, err := c.EncryptRTP(nil, rtpPacket(8, "y")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentEncryptRTCP(t *testing.T) {
	p := AES128_CM_HMAC_SHA1_80
	out, _ := NewContext(p, make([]byte, 16), make([]byte, 14))
	in, _ := NewContext(p, make([]byte, 16), make([]byte, 14))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var pkts [][]byte
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				rtcp := make([]byte, 28)
				rtcp[0], rtcp[1], rtcp[3] = 0x80, 200, 6
				binary.BigEndian.PutUint32(rtcp[4:], uint32(g))
				w, err := out.EncryptRTCP(nil, rtcp)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				pkts = append(pkts, w)
				mu.Unlock()
			}
		}(g)
	}
	wg.Wait()
	for _, w := range pkts {
		if _, err := in.DecryptRTCP(nil, w); err != nil {
			t.Fatalf("packet sealed concurrently did not verify: %v", err)
		}
	}
}

func TestSplitKeysShort(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("no panic")
		} else if s, _ := r.(string); !strings.Contains(s, "srtp:") {
			t.Fatalf("panic %v", r)
		}
	}()
	SplitKeys(AEAD_AES_128_GCM, make([]byte, 10), true)
}
