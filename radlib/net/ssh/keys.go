package ssh

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// PublicKey is an SSH public key.
type PublicKey interface {
	// Type is the key format name, such as "ssh-ed25519".
	Type() string
	// Marshal returns the wire-format key blob.
	Marshal() []byte
	// Verify checks a wire-format signature blob over data.
	Verify(data, sig []byte) error
}

type ed25519Pub struct{ k ed25519.PublicKey }

func (k ed25519Pub) Type() string { return "ssh-ed25519" }
func (k ed25519Pub) Marshal() []byte {
	return buf(nil).str("ssh-ed25519").bytes(k.k)
}
func (k ed25519Pub) Verify(data, sig []byte) error {
	r := &rd{b: sig}
	algo, s := r.str(), r.bytes()
	if r.err != nil || algo != "ssh-ed25519" || len(s) != ed25519.SignatureSize {
		return errors.New("ssh: malformed ed25519 signature")
	}
	if !ed25519.Verify(k.k, data, s) {
		return errors.New("ssh: ed25519 signature verification failed")
	}
	return nil
}

type ecdsaPub struct{ k *ecdsa.PublicKey }

func ecdsaCurveName(c elliptic.Curve) (string, crypto.Hash) {
	switch c {
	case elliptic.P256():
		return "nistp256", crypto.SHA256
	case elliptic.P384():
		return "nistp384", crypto.SHA384
	case elliptic.P521():
		return "nistp521", crypto.SHA512
	}
	return "", 0
}

func (k ecdsaPub) Type() string {
	n, _ := ecdsaCurveName(k.k.Curve)
	return "ecdsa-sha2-" + n
}
func (k ecdsaPub) Marshal() []byte {
	n, _ := ecdsaCurveName(k.k.Curve)
	//lint:ignore SA1019 the uncompressed point encoding is what SSH uses
	pt := elliptic.Marshal(k.k.Curve, k.k.X, k.k.Y)
	return buf(nil).str("ecdsa-sha2-" + n).str(n).bytes(pt)
}
func (k ecdsaPub) Verify(data, sig []byte) error {
	r := &rd{b: sig}
	algo, s := r.str(), r.bytes()
	if r.err != nil || algo != k.Type() {
		return errors.New("ssh: malformed ecdsa signature")
	}
	sr := &rd{b: s}
	rr, ss := sr.mpint(), sr.mpint()
	if sr.err != nil {
		return errors.New("ssh: malformed ecdsa signature")
	}
	_, h := ecdsaCurveName(k.k.Curve)
	hh := h.New()
	hh.Write(data)
	if !ecdsa.Verify(k.k, hh.Sum(nil), rr, ss) {
		return errors.New("ssh: ecdsa signature verification failed")
	}
	return nil
}

type rsaPub struct{ k *rsa.PublicKey }

func (k rsaPub) Type() string { return "ssh-rsa" }
func (k rsaPub) Marshal() []byte {
	return buf(nil).str("ssh-rsa").mpint(big.NewInt(int64(k.k.E))).mpint(k.k.N)
}
func (k rsaPub) Verify(data, sig []byte) error {
	r := &rd{b: sig}
	algo, s := r.str(), r.bytes()
	if r.err != nil {
		return errors.New("ssh: malformed rsa signature")
	}
	var h crypto.Hash
	switch algo {
	case "rsa-sha2-256":
		h = crypto.SHA256
	case "rsa-sha2-512":
		h = crypto.SHA512
	case "ssh-rsa":
		h = crypto.SHA1
	default:
		return fmt.Errorf("ssh: unsupported rsa signature %q", algo)
	}
	hh := h.New()
	hh.Write(data)
	// Some servers strip leading zero bytes from the signature.
	n := k.k.Size()
	if len(s) > n {
		return errors.New("ssh: rsa signature longer than the modulus")
	}
	if len(s) < n {
		s = append(make([]byte, n-len(s)), s...)
	}
	return rsa.VerifyPKCS1v15(k.k, h, hh.Sum(nil), s)
}

// maxRSABits is the largest ssh-rsa modulus ParsePublicKey accepts, as
// OpenSSL's and crypto/cose's.
const maxRSABits = 16384

// ParsePublicKey parses a wire-format key blob. ssh-rsa keys must have
// 1024 to 16384 bits.
func ParsePublicKey(blob []byte) (PublicKey, error) {
	r := &rd{b: blob}
	typ := r.str()
	switch typ {
	case "ssh-ed25519":
		k := r.bytes()
		if r.err != nil || len(k) != ed25519.PublicKeySize {
			return nil, errors.New("ssh: malformed ed25519 key")
		}
		return ed25519Pub{ed25519.PublicKey(append([]byte(nil), k...))}, nil
	case "ssh-rsa":
		e, n := r.mpint(), r.mpint()
		if r.err != nil || !e.IsInt64() || e.Int64() < 3 || e.Int64() >= 1<<31 || n.BitLen() < 1024 {
			return nil, errors.New("ssh: malformed or weak rsa key")
		}
		// An upper bound too: the host key is verified before
		// HostKeyCallback runs, and verifying costs time quadratic in
		// the modulus size (#360). Same cap as crypto/cose.MaxRSABits.
		if n.BitLen() > maxRSABits {
			return nil, fmt.Errorf("ssh: rsa key over %d bits", maxRSABits)
		}
		return rsaPub{&rsa.PublicKey{N: n, E: int(e.Int64())}}, nil
	case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		name := r.str()
		pt := r.bytes()
		var c elliptic.Curve
		switch name {
		case "nistp256":
			c = elliptic.P256()
		case "nistp384":
			c = elliptic.P384()
		case "nistp521":
			c = elliptic.P521()
		}
		if r.err != nil || c == nil || "ecdsa-sha2-"+name != typ {
			return nil, errors.New("ssh: malformed ecdsa key")
		}
		//lint:ignore SA1019 SSH uses the uncompressed point encoding
		x, y := elliptic.Unmarshal(c, pt)
		if x == nil {
			return nil, errors.New("ssh: invalid ecdsa point")
		}
		return ecdsaPub{&ecdsa.PublicKey{Curve: c, X: x, Y: y}}, nil
	}
	return nil, fmt.Errorf("ssh: unsupported key type %q", typ)
}

// NewPublicKey wraps an ed25519, ECDSA or RSA public key.
func NewPublicKey(k crypto.PublicKey) (PublicKey, error) {
	switch k := k.(type) {
	case ed25519.PublicKey:
		return ed25519Pub{k}, nil
	case *ecdsa.PublicKey:
		if n, _ := ecdsaCurveName(k.Curve); n == "" {
			return nil, errors.New("ssh: unsupported curve")
		}
		return ecdsaPub{k}, nil
	case *rsa.PublicKey:
		return rsaPub{k}, nil
	}
	return nil, fmt.Errorf("ssh: unsupported public key type %T", k)
}

// FingerprintSHA256 is the OpenSSH "SHA256:..." fingerprint body (base64,
// no padding).
func FingerprintSHA256(k PublicKey) string {
	s := sha256.Sum256(k.Marshal())
	return base64.RawStdEncoding.EncodeToString(s[:])
}

// FingerprintMD5 is the 32 hex digit MD5 fingerprint used by curl's
// --hostpubmd5.
func FingerprintMD5(k PublicKey) string {
	s := md5.Sum(k.Marshal())
	return fmt.Sprintf("%x", s[:])
}

// MarshalAuthorizedKey renders "type base64" without a trailing newline.
func MarshalAuthorizedKey(k PublicKey) string {
	return k.Type() + " " + base64.StdEncoding.EncodeToString(k.Marshal())
}

// ParseAuthorizedKey parses a "type base64 [comment]" line.
func ParseAuthorizedKey(line string) (PublicKey, error) {
	f := strings.Fields(line)
	if len(f) < 2 {
		return nil, errors.New("ssh: malformed public key line")
	}
	blob, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil {
		return nil, errors.New("ssh: malformed public key line")
	}
	return ParsePublicKey(blob)
}

// Signer holds a private key.
type Signer interface {
	// PublicKey returns the public half of the key.
	PublicKey() PublicKey
	// Sign signs data with the named signature algorithm ("" for the
	// key's default) and returns a wire-format signature blob.
	Sign(data []byte, algo string) ([]byte, error)
}

type keySigner struct {
	pub  PublicKey
	priv crypto.Signer
}

// NewSigner wraps an ed25519, ECDSA or RSA private key.
func NewSigner(k crypto.Signer) (Signer, error) {
	pub, err := NewPublicKey(k.Public())
	if err != nil {
		return nil, err
	}
	return &keySigner{pub: pub, priv: k}, nil
}

func (s *keySigner) PublicKey() PublicKey { return s.pub }

func (s *keySigner) Sign(data []byte, algo string) ([]byte, error) {
	switch k := s.pub.(type) {
	case ed25519Pub:
		sig, err := s.priv.Sign(rand.Reader, data, crypto.Hash(0))
		if err != nil {
			return nil, err
		}
		return buf(nil).str("ssh-ed25519").bytes(sig), nil
	case ecdsaPub:
		_, h := ecdsaCurveName(k.k.Curve)
		hh := h.New()
		hh.Write(data)
		der, err := s.priv.Sign(rand.Reader, hh.Sum(nil), h)
		if err != nil {
			return nil, err
		}
		r, ss, err := parseECDSADER(der)
		if err != nil {
			return nil, err
		}
		return buf(nil).str(k.Type()).bytes(buf(nil).mpint(r).mpint(ss)), nil
	case rsaPub:
		if algo == "" {
			algo = "rsa-sha2-256"
		}
		var h crypto.Hash
		var sum []byte
		switch algo {
		case "rsa-sha2-256":
			h = crypto.SHA256
			x := sha256.Sum256(data)
			sum = x[:]
		case "rsa-sha2-512":
			h = crypto.SHA512
			x := sha512.Sum512(data)
			sum = x[:]
		case "ssh-rsa":
			h = crypto.SHA1
			x := sha1.Sum(data)
			sum = x[:]
		default:
			return nil, fmt.Errorf("ssh: unsupported rsa signature algorithm %q", algo)
		}
		sig, err := s.priv.Sign(rand.Reader, sum, h)
		if err != nil {
			return nil, err
		}
		return buf(nil).str(algo).bytes(sig), nil
	}
	return nil, errors.New("ssh: unsupported key")
}

// parseECDSADER decodes an ASN.1 ECDSA-Sig-Value.
func parseECDSADER(der []byte) (*big.Int, *big.Int, error) {
	bad := errors.New("ssh: malformed ecdsa signature")
	readTL := func(b []byte, tag byte) ([]byte, []byte, error) {
		if len(b) < 2 || b[0] != tag {
			return nil, nil, bad
		}
		l := int(b[1])
		b = b[2:]
		if l&0x80 != 0 {
			n := l & 0x7f
			if n == 0 || n > 2 || len(b) < n {
				return nil, nil, bad
			}
			l = 0
			for i := 0; i < n; i++ {
				l = l<<8 | int(b[i])
			}
			b = b[n:]
		}
		if len(b) < l {
			return nil, nil, bad
		}
		return b[:l], b[l:], nil
	}
	seq, _, err := readTL(der, 0x30)
	if err != nil {
		return nil, nil, err
	}
	rb, rest, err := readTL(seq, 0x02)
	if err != nil {
		return nil, nil, err
	}
	sb, _, err := readTL(rest, 0x02)
	if err != nil {
		return nil, nil, err
	}
	return new(big.Int).SetBytes(rb), new(big.Int).SetBytes(sb), nil
}
