package keyring

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"testing"
)

// The key both sides derive, computed independently of sessionKey: the
// shared secret padded to 128 bytes, then RFC 5869 HKDF-SHA256 with an
// all-zero salt and empty info, written out with HMAC.
func TestSessionKey(t *testing.T) {
	for range 20 {
		a, err := newDHKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		b, err := newDHKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if len(a.pub) != 128 || len(b.pub) != 128 {
			t.Fatal("public key not padded")
		}
		ka, err := a.sessionKey(b.pub)
		if err != nil {
			t.Fatal(err)
		}
		kb, err := b.sessionKey(a.pub)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ka, kb) || len(ka) != 16 {
			t.Fatalf("keys differ: %x %x", ka, kb)
		}
		shared := new(big.Int).Exp(new(big.Int).SetBytes(b.pub), a.priv, dhPrime).FillBytes(make([]byte, 128))
		ext := hmac.New(sha256.New, make([]byte, 32))
		ext.Write(shared)
		exp := hmac.New(sha256.New, ext.Sum(nil))
		exp.Write([]byte{1})
		if want := exp.Sum(nil)[:16]; !bytes.Equal(ka, want) {
			t.Fatalf("key %x, want %x", ka, want)
		}
	}
	// Leading zero bytes in the peer's key are accepted.
	a, _ := newDHKey(rand.Reader)
	if _, err := a.sessionKey([]byte{0, 0, 5}); err != nil {
		t.Errorf("short key: %v", err)
	}
}

func TestSessionKeyDegenerate(t *testing.T) {
	a, _ := newDHKey(rand.Reader)
	p := dhPrime.Bytes()
	pm1 := new(big.Int).Sub(dhPrime, big.NewInt(1)).Bytes()
	for _, peer := range [][]byte{
		nil, {0}, {1}, make([]byte, 128), pm1, p,
		bytes.Repeat([]byte{0xff}, 128),                    // above p
		append([]byte{0}, bytes.Repeat([]byte{2}, 128)...), // too long
	} {
		if k, err := a.sessionKey(peer); err == nil {
			t.Errorf("peer %x accepted: %x", peer, k)
		}
	}
}

func TestCipher(t *testing.T) {
	key := make([]byte, 16)
	rand.Read(key)
	for n := range 100 {
		plain := bytes.Repeat([]byte{byte(n)}, n)
		iv, ct, err := encrypt(key, plain)
		if err != nil {
			t.Fatal(err)
		}
		if len(ct) != (n/16+1)*16 || len(iv) != 16 {
			t.Fatalf("%d: %d bytes", n, len(ct))
		}
		got, err := decrypt(key, iv, ct)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("%d: %x %v", n, got, err)
		}
	}
	// IVs are fresh.
	iv1, _, _ := encrypt(key, []byte("x"))
	iv2, _, _ := encrypt(key, []byte("x"))
	if bytes.Equal(iv1, iv2) {
		t.Error("IV reused")
	}
}

// Every malformed padding is refused, and every well-formed one accepted.
func TestPadding(t *testing.T) {
	key := make([]byte, 16)
	iv := make([]byte, 16)
	rand.Read(key)
	rand.Read(iv)
	block, _ := aes.NewCipher(key)
	seal := func(plain []byte) []byte {
		ct := make([]byte, len(plain))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, plain)
		return ct
	}
	for last := range 256 {
		for _, wrongAt := range []int{-1, 1, 15} {
			buf := bytes.Repeat([]byte{byte(last)}, 32)
			if wrongAt >= 0 && wrongAt < last {
				buf[31-wrongAt] ^= 0x80
			}
			got, err := decrypt(key, iv, seal(buf))
			ok := last >= 1 && last <= 16 && (wrongAt < 0 || wrongAt >= last)
			if ok != (err == nil) {
				t.Fatalf("last %d wrong at %d: %v", last, wrongAt, err)
			}
			if ok && len(got) != 32-last {
				t.Fatalf("last %d: %d bytes", last, len(got))
			}
		}
	}
	for _, c := range []struct{ iv, ct []byte }{
		{iv, nil}, {iv, make([]byte, 15)}, {iv, make([]byte, 17)},
		{iv[:15], make([]byte, 16)}, {nil, make([]byte, 16)},
	} {
		if _, err := decrypt(key, c.iv, c.ct); err != errCrypto {
			t.Errorf("iv %d ct %d: %v", len(c.iv), len(c.ct), err)
		}
	}
}

func FuzzDecrypt(f *testing.F) {
	key := bytes.Repeat([]byte{7}, 16)
	iv, ct, _ := encrypt(key, []byte("secret"))
	f.Add(iv, ct)
	f.Add([]byte{}, []byte{})
	f.Fuzz(func(t *testing.T, iv, ct []byte) {
		out, err := decrypt(key, iv, ct)
		if err == nil && len(out) >= len(ct) {
			t.Fatalf("%d bytes from %d", len(out), len(ct))
		}
	})
}
