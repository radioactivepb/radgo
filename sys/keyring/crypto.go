package keyring

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"math/big"
)

// The "dh-ietf1024-sha256-aes128-cbc-pkcs7" algorithm of the Secret Service
// API: Diffie-Hellman in the 1024-bit MODP group of RFC 2409 (the Second
// Oakley Group, generator 2), HKDF-SHA256 of the shared secret with no salt
// and no info giving a 128-bit key, and AES-128-CBC with PKCS #7 padding and
// a fresh IV for each secret.
const algDH = "dh-ietf1024-sha256-aes128-cbc-pkcs7"

var (
	dhPrime, _ = new(big.Int).SetString(
		"FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD1"+
			"29024E088A67CC74020BBEA63B139B22514A08798E3404DD"+
			"EF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245"+
			"E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED"+
			"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381"+
			"FFFFFFFFFFFFFFFF", 16)
	dhGenerator = big.NewInt(2)
	primeLen    = 128
)

var errCrypto = errors.New("keyring: bad encrypted secret")

// dhKey is our half of the key exchange.
type dhKey struct {
	priv *big.Int
	pub  []byte // big-endian, padded to the prime's length
}

func newDHKey(r io.Reader) (*dhKey, error) {
	// A private exponent in [2, p-2].
	max := new(big.Int).Sub(dhPrime, big.NewInt(3))
	x, err := rand.Int(r, max)
	if err != nil {
		return nil, err
	}
	x.Add(x, big.NewInt(2))
	y := new(big.Int).Exp(dhGenerator, x, dhPrime)
	return &dhKey{priv: x, pub: pad(y.Bytes(), primeLen)}, nil
}

func pad(b []byte, n int) []byte {
	if len(b) >= n {
		return b
	}
	out := make([]byte, n)
	copy(out[n-len(b):], b)
	return out
}

// sessionKey derives the AES key from the service's public key. Public keys
// outside (1, p-1) would make the shared secret predictable, so they are
// refused.
func (k *dhKey) sessionKey(peer []byte) ([]byte, error) {
	if len(peer) == 0 || len(peer) > primeLen {
		return nil, errors.New("keyring: the service's public key has the wrong size")
	}
	y := new(big.Int).SetBytes(peer)
	pm1 := new(big.Int).Sub(dhPrime, big.NewInt(1))
	if y.Cmp(big.NewInt(1)) <= 0 || y.Cmp(pm1) >= 0 {
		return nil, errors.New("keyring: the service's public key is degenerate")
	}
	shared := pad(new(big.Int).Exp(y, k.priv, dhPrime).Bytes(), primeLen)
	defer clear(shared)
	return hkdf.Key(sha256.New, shared, nil, "", 16)
}

// encrypt returns a fresh IV and the ciphertext of plain.
func encrypt(key, plain []byte) (iv, ct []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	iv = make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return nil, nil, err
	}
	n := aes.BlockSize - len(plain)%aes.BlockSize
	buf := make([]byte, len(plain)+n)
	copy(buf, plain)
	for i := len(plain); i < len(buf); i++ {
		buf[i] = byte(n)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(buf, buf)
	return iv, buf, nil
}

// decrypt checks and removes the padding. Errors say nothing about which
// check failed.
func decrypt(key, iv, ct []byte) ([]byte, error) {
	if len(iv) != aes.BlockSize || len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, errCrypto
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(buf, ct)
	n := int(buf[len(buf)-1])
	good := subtle.ConstantTimeLessOrEq(1, n) & subtle.ConstantTimeLessOrEq(n, aes.BlockSize)
	for i := 1; i <= aes.BlockSize; i++ {
		// Every padding byte must equal n; bytes before the padding are
		// not checked. The loop runs the same whatever n is.
		inPad := subtle.ConstantTimeLessOrEq(i, n)
		same := subtle.ConstantTimeByteEq(buf[len(buf)-i], byte(n))
		good &= same | (inPad ^ 1)
	}
	if good != 1 {
		clear(buf)
		return nil, errCrypto
	}
	out := append([]byte(nil), buf[:len(buf)-n]...)
	clear(buf)
	return out, nil
}
