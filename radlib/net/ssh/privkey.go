package ssh

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"

	"git.radon.win/radon/radlib-go/v2/crypto/pkcs8"
)

// ErrPassphraseRequired is returned for an encrypted key without a passphrase.
var ErrPassphraseRequired = errors.New("ssh: private key is encrypted; a passphrase is required")

// ErrBadPassphrase is returned when decryption fails.
var ErrBadPassphrase = errors.New("ssh: wrong passphrase for private key")

// ParsePrivateKey parses an OpenSSH, PKCS#1, SEC1 or PKCS#8 private key,
// decrypting it with passphrase when it is encrypted.
func ParsePrivateKey(data, passphrase []byte) (Signer, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("ssh: no PEM data in private key file")
	}
	if block.Type == "OPENSSH PRIVATE KEY" {
		return parseOpenSSH(block.Bytes, passphrase)
	}
	if pkcs8.IsEncrypted(block) {
		if len(passphrase) == 0 {
			return nil, ErrPassphraseRequired
		}
		var err error
		if block, err = pkcs8.DecryptPEM(block, passphrase); err != nil {
			if errors.Is(err, pkcs8.ErrIncorrectPassword) {
				return nil, ErrBadPassphrase
			}
			return nil, fmt.Errorf("ssh: %w", err)
		}
	}
	var key any
	var err error
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("ssh: unsupported key type %q", block.Type)
	}
	if err != nil {
		if pkcs8.IsEncrypted(&pem.Block{Type: block.Type, Headers: map[string]string{}}) || len(passphrase) > 0 {
			return nil, ErrBadPassphrase
		}
		return nil, err
	}
	s, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("ssh: unsupported private key")
	}
	return NewSigner(s)
}

func parseOpenSSH(b, passphrase []byte) (Signer, error) {
	const magic = "openssh-key-v1\x00"
	if !bytes.HasPrefix(b, []byte(magic)) {
		return nil, errors.New("ssh: invalid OpenSSH key")
	}
	r := &rd{b: b[len(magic):]}
	cipherName, kdfName, kdfOpts := r.str(), r.str(), r.bytes()
	n := r.u32()
	r.bytes() // public key
	priv := r.bytes()
	if r.err != nil || n != 1 {
		return nil, errors.New("ssh: invalid OpenSSH key")
	}
	if cipherName != "none" {
		if len(passphrase) == 0 {
			return nil, ErrPassphraseRequired
		}
		if kdfName != "bcrypt" {
			return nil, fmt.Errorf("ssh: unsupported key derivation %q", kdfName)
		}
		kr := &rd{b: kdfOpts}
		salt, rounds := kr.bytes(), kr.u32()
		if kr.err != nil || rounds == 0 || rounds > 1<<20 {
			return nil, errors.New("ssh: invalid bcrypt parameters")
		}
		var keyLen, ivLen int
		switch cipherName {
		case "aes256-ctr", "aes256-cbc":
			keyLen, ivLen = 32, 16
		case "aes128-ctr", "aes128-cbc":
			keyLen, ivLen = 16, 16
		case "aes256-gcm@openssh.com":
			keyLen, ivLen = 32, 12
		default:
			return nil, fmt.Errorf("ssh: unsupported key cipher %q", cipherName)
		}
		k := bcryptPBKDF(passphrase, salt, int(rounds), keyLen+ivLen)
		blk, _ := aes.NewCipher(k[:keyLen])
		iv := k[keyLen:]
		switch cipherName {
		case "aes256-ctr", "aes128-ctr":
			cipher.NewCTR(blk, iv).XORKeyStream(priv, priv)
		case "aes256-cbc", "aes128-cbc":
			if len(priv)%aes.BlockSize != 0 {
				return nil, errors.New("ssh: invalid encrypted key length")
			}
			cipher.NewCBCDecrypter(blk, iv).CryptBlocks(priv, priv)
		case "aes256-gcm@openssh.com":
			// The tag follows the encrypted section.
			tag := r.b
			if len(tag) < 16 {
				return nil, errors.New("ssh: missing GCM tag")
			}
			g, _ := cipher.NewGCM(blk)
			out, err := g.Open(nil, iv, append(append([]byte(nil), priv...), tag[:16]...), nil)
			if err != nil {
				return nil, ErrBadPassphrase
			}
			priv = out
		}
	}
	pr := &rd{b: priv}
	if c1, c2 := pr.u32(), pr.u32(); pr.err != nil || c1 != c2 {
		return nil, ErrBadPassphrase
	}
	typ := pr.str()
	var key crypto.Signer
	switch typ {
	case "ssh-ed25519":
		pr.bytes()
		k := pr.bytes()
		if pr.err != nil || len(k) != ed25519.PrivateKeySize {
			return nil, errors.New("ssh: invalid ed25519 key")
		}
		key = ed25519.PrivateKey(append([]byte(nil), k...))
	case "ssh-rsa":
		nn, e, d, iqmp, p, q := pr.mpint(), pr.mpint(), pr.mpint(), pr.mpint(), pr.mpint(), pr.mpint()
		_ = iqmp
		if pr.err != nil || !e.IsInt64() {
			return nil, errors.New("ssh: invalid rsa key")
		}
		rk := &rsa.PrivateKey{PublicKey: rsa.PublicKey{N: nn, E: int(e.Int64())}, D: d, Primes: []*big.Int{p, q}}
		if err := rk.Validate(); err != nil {
			return nil, err
		}
		rk.Precompute()
		key = rk
	case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		curveName := pr.str()
		pt := pr.bytes()
		d := pr.mpint()
		var c elliptic.Curve
		switch curveName {
		case "nistp256":
			c = elliptic.P256()
		case "nistp384":
			c = elliptic.P384()
		case "nistp521":
			c = elliptic.P521()
		}
		if pr.err != nil || c == nil {
			return nil, errors.New("ssh: invalid ecdsa key")
		}
		//lint:ignore SA1019 SSH uses the uncompressed point encoding
		x, y := elliptic.Unmarshal(c, pt)
		if x == nil {
			return nil, errors.New("ssh: invalid ecdsa key")
		}
		key = &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: c, X: x, Y: y}, D: d}
	default:
		return nil, fmt.Errorf("ssh: unsupported key type %q", typ)
	}
	return NewSigner(key)
}

// --- bcrypt_pbkdf (OpenSSH) over Blowfish ---

type blowfish struct {
	p [18]uint32
	s [4][256]uint32
}

func newBlowfishState() *blowfish {
	b := &blowfish{p: bfP}
	b.s[0], b.s[1], b.s[2], b.s[3] = bfS0, bfS1, bfS2, bfS3
	return b
}

func (b *blowfish) f(x uint32) uint32 {
	return ((b.s[0][x>>24] + b.s[1][(x>>16)&0xff]) ^ b.s[2][(x>>8)&0xff]) + b.s[3][x&0xff]
}

func (b *blowfish) encrypt(l, r uint32) (uint32, uint32) {
	for i := 0; i < 16; i += 2 {
		l ^= b.p[i]
		r ^= b.f(l)
		r ^= b.p[i+1]
		l ^= b.f(r)
	}
	l ^= b.p[16]
	r ^= b.p[17]
	return r, l
}

func stream2word(data []byte, j *int) uint32 {
	var w uint32
	for i := 0; i < 4; i++ {
		if *j >= len(data) {
			*j = 0
		}
		w = w<<8 | uint32(data[*j])
		*j++
	}
	return w
}

// expand is Blowfish_expandstate (salt != nil) or Blowfish_expand0state.
func (b *blowfish) expand(key, salt []byte) {
	j := 0
	for i := range b.p {
		b.p[i] ^= stream2word(key, &j)
	}
	var l, r uint32
	j = 0
	next := func() {
		if salt != nil {
			l ^= stream2word(salt, &j)
			r ^= stream2word(salt, &j)
		}
		l, r = b.encrypt(l, r)
	}
	for i := 0; i < 18; i += 2 {
		next()
		b.p[i], b.p[i+1] = l, r
	}
	for s := 0; s < 4; s++ {
		for i := 0; i < 256; i += 2 {
			next()
			b.s[s][i], b.s[s][i+1] = l, r
		}
	}
}

func bcryptHash(sha2pass, sha2salt []byte) []byte {
	b := newBlowfishState()
	b.expand(sha2pass, sha2salt)
	for i := 0; i < 64; i++ {
		b.expand(sha2salt, nil)
		b.expand(sha2pass, nil)
	}
	magic := []byte("OxychromaticBlowfishSwatDynamite")
	var cdata [8]uint32
	j := 0
	for i := range cdata {
		cdata[i] = stream2word(magic, &j)
	}
	for i := 0; i < 64; i++ {
		for k := 0; k < 8; k += 2 {
			cdata[k], cdata[k+1] = b.encrypt(cdata[k], cdata[k+1])
		}
	}
	out := make([]byte, 32)
	for i, w := range cdata {
		binary.LittleEndian.PutUint32(out[4*i:], w)
	}
	return out
}

func bcryptPBKDF(pass, salt []byte, rounds, keyLen int) []byte {
	stride := (keyLen + 31) / 32
	amt := (keyLen + stride - 1) / stride
	key := make([]byte, keyLen)
	sha2pass := sha512.Sum512(pass)
	remaining := keyLen
	for count := 1; remaining > 0; count++ {
		cs := binary.BigEndian.AppendUint32(append([]byte(nil), salt...), uint32(count))
		sha2salt := sha512.Sum512(cs)
		tmp := bcryptHash(sha2pass[:], sha2salt[:])
		out := append([]byte(nil), tmp...)
		for i := 1; i < rounds; i++ {
			sha2salt = sha512.Sum512(tmp)
			tmp = bcryptHash(sha2pass[:], sha2salt[:])
			for k := range out {
				out[k] ^= tmp[k]
			}
		}
		amt = min(amt, remaining)
		var i int
		for i = 0; i < amt; i++ {
			dest := i*stride + (count - 1)
			if dest >= keyLen {
				break
			}
			key[dest] = out[i]
		}
		remaining -= i
	}
	return key
}
