// Package cose implements the parts of CBOR Object Signing and Encryption
// (RFC 9052, RFC 9053) that apps meet most: COSE_Key public keys (as
// WebAuthn, passkeys and CWTs carry them) and COSE_Sign1 signed messages.
//
// Supported algorithms: ES256, ES384, ES512, EdDSA/Ed25519, PS256, PS384,
// PS512, RS256, RS384, RS512 and RS1 (verification only, for TPM
// attestations). ES256K and Ed448 are not supported: the standard library
// has neither curve.
//
// # Quick start
//
//	msg, err := cose.SignSign1(priv, cose.ES256, payload, nil, nil, nil)
//	if err != nil {
//		return err
//	}
//	s, err := cose.ParseSign1(msg)
//	if err == nil {
//		err = s.Verify(key, nil) // key is a *cose.Key for the signer
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package cose

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	_ "crypto/sha1"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"

	"git.radon.win/radon/radgo/radlib/encoding/cbor"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Algorithm identifiers (IANA COSE Algorithms registry).
const (
	ES256   = -7
	ES384   = -35
	ES512   = -36
	EdDSA   = -8
	Ed25519 = -19 // fully specified (RFC 9864)
	PS256   = -37
	PS384   = -38
	PS512   = -39
	RS256   = -257
	RS384   = -258
	RS512   = -259
	RS1     = -65535
	ES256K  = -47 // recognised, not supported
)

// Key types and curves.
const (
	KtyOKP = 1
	KtyEC2 = 2
	KtyRSA = 3

	CrvP256    = 1
	CrvP384    = 2
	CrvP521    = 3
	CrvX25519  = 4
	CrvEd25519 = 6
	CrvEd448   = 7
)

// MaxRSABits is the largest RSA modulus ParseKey and VerifyWith accept.
const MaxRSABits = 16384

// ErrUnsupported is returned (wrapped) for keys and algorithms this
// package cannot use.
var ErrUnsupported = errs.Unsupported("cose: unsupported")

// ErrVerification is returned when a signature does not verify.
var ErrVerification = errors.New("cose: signature verification failed")

// Key is a COSE_Key public key.
type Key struct {
	Type      int    // kty
	Algorithm int    // alg (0 if absent)
	KeyID     []byte // kid
	// Public is *ecdsa.PublicKey, ed25519.PublicKey or *rsa.PublicKey.
	Public crypto.PublicKey
}

type rawKey struct {
	Kty int             `cbor:"1,keyasint"`
	Kid []byte          `cbor:"2,keyasint,omitempty"`
	Alg int             `cbor:"3,keyasint,omitempty"`
	Crv int             `cbor:"-1,keyasint,omitempty"` // also RSA n (-1)
	X   cbor.RawMessage `cbor:"-2,keyasint,omitempty"` // EC x / OKP x / RSA e
	Y   cbor.RawMessage `cbor:"-3,keyasint,omitempty"` // EC y (bytes or bool)
	D   cbor.RawMessage `cbor:"-4,keyasint,omitempty"`
}

// ParseKey parses a CBOR-encoded COSE_Key holding a public key. Private
// key members are rejected, as are trailing bytes, unsupported key types
// and curves, EC points not on the curve, RSA moduli over MaxRSABits and
// RSA exponents that are even, below 3 or over 2^31-1 (the largest
// crypto/rsa verifies with).
func ParseKey(data []byte) (*Key, error) {
	k, rest, err := ParseKeyPrefix(data)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, errors.New("cose: trailing data after COSE_Key")
	}
	return k, nil
}

// ParseKeyPrefix parses a COSE_Key at the start of data and returns the
// rest (WebAuthn authenticator data puts extensions after the key). It
// applies the checks of ParseKey except the one for trailing bytes. The
// rest aliases data.
func ParseKeyPrefix(data []byte) (*Key, []byte, error) {
	var m map[int]cbor.RawMessage
	rest, err := cbor.DecOptions{}.UnmarshalFirst(data, &m)
	if err != nil {
		return nil, nil, fmt.Errorf("cose: key: %w", err)
	}
	k := &Key{}
	getInt := func(label int) (int, bool, error) {
		raw, ok := m[label]
		if !ok {
			return 0, false, nil
		}
		var v int
		if err := cbor.Unmarshal(raw, &v); err != nil {
			return 0, true, fmt.Errorf("cose: key label %d is not an integer", label)
		}
		return v, true, nil
	}
	getBytes := func(label int) ([]byte, bool, error) {
		raw, ok := m[label]
		if !ok {
			return nil, false, nil
		}
		var v []byte
		if err := cbor.Unmarshal(raw, &v); err != nil {
			return nil, true, fmt.Errorf("cose: key label %d is not a byte string", label)
		}
		return v, true, nil
	}
	var ok bool
	if k.Type, ok, err = getInt(1); err != nil {
		return nil, nil, err
	} else if !ok {
		return nil, nil, errors.New("cose: key without kty")
	}
	if k.Algorithm, _, err = getInt(3); err != nil {
		return nil, nil, err
	}
	if k.KeyID, _, err = getBytes(2); err != nil {
		return nil, nil, err
	}
	switch k.Type {
	case KtyEC2:
		if _, priv := m[-4]; priv {
			return nil, nil, errors.New("cose: key contains private material")
		}
		crv, ok, err := getInt(-1)
		if err != nil || !ok {
			return nil, nil, errors.New("cose: EC2 key without crv")
		}
		var curve elliptic.Curve
		switch crv {
		case CrvP256:
			curve = elliptic.P256()
		case CrvP384:
			curve = elliptic.P384()
		case CrvP521:
			curve = elliptic.P521()
		default:
			return nil, nil, fmt.Errorf("%w: EC2 curve %d", ErrUnsupported, crv)
		}
		size := (curve.Params().BitSize + 7) / 8
		x, ok, err := getBytes(-2)
		if err != nil || !ok || len(x) != size {
			return nil, nil, errors.New("cose: EC2 key x missing or the wrong length")
		}
		var pt []byte
		if y, ok, err := getBytes(-3); err == nil && ok {
			if len(y) != size {
				return nil, nil, errors.New("cose: EC2 key y has the wrong length")
			}
			pt = append(append([]byte{4}, x...), y...)
		} else {
			var sign bool
			if raw, has := m[-3]; !has || cbor.Unmarshal(raw, &sign) != nil {
				return nil, nil, errors.New("cose: EC2 key y missing")
			}
			prefix := byte(2)
			if sign {
				prefix = 3
			}
			pt = append([]byte{prefix}, x...)
		}
		pub, err := ecdsaFromPoint(curve, pt)
		if err != nil {
			return nil, nil, err
		}
		k.Public = pub
	case KtyOKP:
		if _, priv := m[-4]; priv {
			return nil, nil, errors.New("cose: key contains private material")
		}
		crv, ok, err := getInt(-1)
		if err != nil || !ok {
			return nil, nil, errors.New("cose: OKP key without crv")
		}
		if crv != CrvEd25519 {
			return nil, nil, fmt.Errorf("%w: OKP curve %d", ErrUnsupported, crv)
		}
		x, ok, err := getBytes(-2)
		if err != nil || !ok || len(x) != ed25519.PublicKeySize {
			return nil, nil, errors.New("cose: Ed25519 key x missing or the wrong length")
		}
		k.Public = ed25519.PublicKey(x)
	case KtyRSA:
		for _, l := range []int{-3, -4, -5, -6, -7, -8, -9, -10, -11, -12} {
			if _, priv := m[l]; priv {
				return nil, nil, errors.New("cose: key contains private material")
			}
		}
		n, ok1, err1 := getBytes(-1)
		e, ok2, err2 := getBytes(-2)
		if err1 != nil || err2 != nil || !ok1 || !ok2 || len(n) == 0 || len(e) == 0 || len(e) > 4 {
			return nil, nil, errors.New("cose: RSA key n or e missing or invalid")
		}
		ev := new(big.Int).SetBytes(e).Int64()
		// crypto/rsa refuses exponents over 2^31-1, and on 32-bit
		// platforms int(ev) would wrap.
		if ev < 3 || ev&1 == 0 || ev > 1<<31-1 {
			return nil, nil, errors.New("cose: RSA exponent out of range")
		}
		// Keys often come from the other side (a WebAuthn client registers
		// its own), and verification cost grows with the square of the
		// modulus, so its size is bounded.
		if len(n) > MaxRSABits/8+1 {
			return nil, nil, fmt.Errorf("cose: RSA modulus over %d bits", MaxRSABits)
		}
		k.Public = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(ev)}
	default:
		return nil, nil, fmt.Errorf("%w: key type %d", ErrUnsupported, k.Type)
	}
	return k, rest, nil
}

func ecdsaFromPoint(curve elliptic.Curve, pt []byte) (*ecdsa.PublicKey, error) {
	var x, y *big.Int
	if pt[0] == 4 {
		x, y = elliptic.Unmarshal(curve, pt) //nolint:staticcheck // validates the point
	} else {
		x, y = elliptic.UnmarshalCompressed(curve, pt)
	}
	if x == nil {
		return nil, errors.New("cose: EC point is not on the curve")
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// NewKey wraps a Go public key for algorithm alg (0 to leave alg out).
func NewKey(pub crypto.PublicKey, alg int) (*Key, error) {
	switch p := pub.(type) {
	case *ecdsa.PublicKey:
		return &Key{Type: KtyEC2, Algorithm: alg, Public: p}, nil
	case ed25519.PublicKey:
		return &Key{Type: KtyOKP, Algorithm: alg, Public: p}, nil
	case *rsa.PublicKey:
		return &Key{Type: KtyRSA, Algorithm: alg, Public: p}, nil
	}
	return nil, fmt.Errorf("%w: Go key type %T", ErrUnsupported, pub)
}

// Marshal returns the CBOR encoding of the key.
func (k *Key) Marshal() ([]byte, error) {
	m := map[int]any{1: k.Type}
	if k.Algorithm != 0 {
		m[3] = k.Algorithm
	}
	if k.KeyID != nil {
		m[2] = k.KeyID
	}
	switch p := k.Public.(type) {
	case *ecdsa.PublicKey:
		crv := map[elliptic.Curve]int{elliptic.P256(): CrvP256, elliptic.P384(): CrvP384, elliptic.P521(): CrvP521}[p.Curve]
		if crv == 0 {
			return nil, fmt.Errorf("%w: curve %s", ErrUnsupported, p.Curve.Params().Name)
		}
		size := (p.Curve.Params().BitSize + 7) / 8
		m[-1], m[-2], m[-3] = crv, p.X.FillBytes(make([]byte, size)), p.Y.FillBytes(make([]byte, size))
	case ed25519.PublicKey:
		m[-1], m[-2] = CrvEd25519, []byte(p)
	case *rsa.PublicKey:
		m[-1], m[-2] = p.N.Bytes(), big.NewInt(int64(p.E)).Bytes()
	default:
		return nil, fmt.Errorf("%w: Go key type %T", ErrUnsupported, k.Public)
	}
	return cbor.Marshal(m)
}

type algInfo struct {
	family string // "ES", "Ed", "PS", "RS"
	hash   crypto.Hash
	curve  elliptic.Curve
}

func lookupAlg(alg int) (algInfo, error) {
	switch alg {
	case ES256:
		return algInfo{"ES", crypto.SHA256, elliptic.P256()}, nil
	case ES384:
		return algInfo{"ES", crypto.SHA384, elliptic.P384()}, nil
	case ES512:
		return algInfo{"ES", crypto.SHA512, elliptic.P521()}, nil
	case EdDSA, Ed25519:
		return algInfo{"Ed", 0, nil}, nil
	case PS256:
		return algInfo{"PS", crypto.SHA256, nil}, nil
	case PS384:
		return algInfo{"PS", crypto.SHA384, nil}, nil
	case PS512:
		return algInfo{"PS", crypto.SHA512, nil}, nil
	case RS256:
		return algInfo{"RS", crypto.SHA256, nil}, nil
	case RS384:
		return algInfo{"RS", crypto.SHA384, nil}, nil
	case RS512:
		return algInfo{"RS", crypto.SHA512, nil}, nil
	case RS1:
		return algInfo{"RS", crypto.SHA1, nil}, nil
	}
	return algInfo{}, fmt.Errorf("%w: algorithm %d", ErrUnsupported, alg)
}

// SignatureFormat says how ECDSA signatures are encoded.
type SignatureFormat int

const (
	// Raw is COSE's r||s encoding (RFC 9053 section 2.1).
	Raw SignatureFormat = iota
	// ASN1 is DER, as WebAuthn assertions and X.509 use.
	ASN1
)

// Verify checks sig over data with the key and algorithm alg (the key's
// own Algorithm when alg is 0). format matters only for ECDSA.
func (k *Key) Verify(alg int, data, sig []byte, format SignatureFormat) error {
	if alg == 0 {
		alg = k.Algorithm
	}
	if k.Algorithm != 0 && alg != k.Algorithm {
		return fmt.Errorf("cose: key is for algorithm %d, not %d", k.Algorithm, alg)
	}
	return VerifyWith(k.Public, alg, data, sig, format)
}

// VerifyWith checks sig over data with any supported Go public key. RSA
// keys must have 2048 to MaxRSABits bits.
func VerifyWith(pub crypto.PublicKey, alg int, data, sig []byte, format SignatureFormat) error {
	a, err := lookupAlg(alg)
	if err != nil {
		return err
	}
	switch a.family {
	case "ES":
		p, ok := pub.(*ecdsa.PublicKey)
		if !ok || p.Curve != a.curve {
			return fmt.Errorf("cose: algorithm %d needs an ECDSA %s key", alg, a.curve.Params().Name)
		}
		h := a.hash.New()
		h.Write(data)
		d := h.Sum(nil)
		if format == ASN1 {
			if !ecdsa.VerifyASN1(p, d, sig) {
				return ErrVerification
			}
			return nil
		}
		size := (a.curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return ErrVerification
		}
		if !ecdsa.Verify(p, d, new(big.Int).SetBytes(sig[:size]), new(big.Int).SetBytes(sig[size:])) {
			return ErrVerification
		}
		return nil
	case "Ed":
		p, ok := pub.(ed25519.PublicKey)
		if !ok {
			return fmt.Errorf("cose: algorithm %d needs an Ed25519 key", alg)
		}
		if !ed25519.Verify(p, data, sig) {
			return ErrVerification
		}
		return nil
	case "PS", "RS":
		p, ok := pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("cose: algorithm %d needs an RSA key", alg)
		}
		if p.N.BitLen() < 2048 {
			return fmt.Errorf("cose: RSA key is %d bits; 2048 is the minimum", p.N.BitLen())
		}
		if p.N.BitLen() > MaxRSABits {
			return fmt.Errorf("cose: RSA key is %d bits; %d is the maximum", p.N.BitLen(), MaxRSABits)
		}
		h := a.hash.New()
		h.Write(data)
		d := h.Sum(nil)
		if a.family == "PS" {
			err = rsa.VerifyPSS(p, a.hash, d, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: a.hash})
		} else {
			err = rsa.VerifyPKCS1v15(p, a.hash, d, sig)
		}
		if err != nil {
			return ErrVerification
		}
		return nil
	}
	return fmt.Errorf("%w: algorithm %d", ErrUnsupported, alg)
}

// SignWith signs data with a crypto.Signer for algorithm alg. RS1 is
// refused.
func SignWith(signer crypto.Signer, alg int, data []byte, format SignatureFormat, rnd io.Reader) ([]byte, error) {
	a, err := lookupAlg(alg)
	if err != nil {
		return nil, err
	}
	if alg == RS1 {
		return nil, fmt.Errorf("%w: signing with RS1", ErrUnsupported)
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	switch a.family {
	case "Ed":
		return signer.Sign(rnd, data, crypto.Hash(0))
	case "ES":
		p, ok := signer.Public().(*ecdsa.PublicKey)
		if !ok || p.Curve != a.curve {
			return nil, fmt.Errorf("cose: algorithm %d needs an ECDSA %s key", alg, a.curve.Params().Name)
		}
		h := a.hash.New()
		h.Write(data)
		der, err := signer.Sign(rnd, h.Sum(nil), a.hash)
		if err != nil || format == ASN1 {
			return der, err
		}
		var s struct{ R, S *big.Int }
		if _, err := asn1.Unmarshal(der, &s); err != nil {
			return nil, err
		}
		size := (a.curve.Params().BitSize + 7) / 8
		out := make([]byte, 2*size)
		s.R.FillBytes(out[:size])
		s.S.FillBytes(out[size:])
		return out, nil
	default:
		h := a.hash.New()
		h.Write(data)
		var opts crypto.SignerOpts = a.hash
		if a.family == "PS" {
			opts = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: a.hash}
		}
		return signer.Sign(rnd, h.Sum(nil), opts)
	}
}

// Sign1 is a COSE_Sign1 message (RFC 9052 section 4.2).
type Sign1 struct {
	// Protected holds the protected header parameters (label 1 is alg).
	Protected map[any]any
	// Unprotected holds unprotected header parameters.
	Unprotected map[any]any
	Payload     []byte
	Signature   []byte

	protectedRaw []byte
}

type sign1Array struct {
	_           struct{} `cbor:",toarray"`
	Protected   []byte
	Unprotected map[any]any
	Payload     []byte
	Signature   []byte
}

// ParseSign1 parses a COSE_Sign1, with or without tag 18.
func ParseSign1(data []byte) (*Sign1, error) {
	var tagged cbor.RawTag
	if cbor.Unmarshal(data, &tagged) == nil {
		if tagged.Number != 18 {
			return nil, fmt.Errorf("cose: tag %d is not COSE_Sign1", tagged.Number)
		}
		data = tagged.Content
	}
	var a sign1Array
	if err := cbor.Unmarshal(data, &a); err != nil {
		return nil, fmt.Errorf("cose: COSE_Sign1: %w", err)
	}
	s := &Sign1{Unprotected: a.Unprotected, Payload: a.Payload, Signature: a.Signature, protectedRaw: a.Protected}
	if len(a.Protected) > 0 {
		if err := cbor.Unmarshal(a.Protected, &s.Protected); err != nil {
			return nil, fmt.Errorf("cose: protected header: %w", err)
		}
	}
	return s, nil
}

// Algorithm returns the "alg" header (label 1), from the protected
// header or, failing that, the unprotected one. It returns 0 when alg is
// absent, not an integer or does not fit an int.
func (s *Sign1) Algorithm() int {
	v, ok := s.Protected[uint64(1)]
	if !ok {
		v = s.Unprotected[uint64(1)]
	}
	// int(v) must not wrap: 2^64-7 (a uint64) and, on 32-bit platforms,
	// -7-2^32 would otherwise read as ES256.
	switch v := v.(type) {
	case int64:
		if int64(int(v)) == v {
			return int(v)
		}
	case uint64:
		if v <= math.MaxInt {
			return int(v)
		}
	case int:
		return v
	}
	return 0
}

func (s *Sign1) toBeSigned(externalAAD []byte) ([]byte, error) {
	if externalAAD == nil {
		externalAAD = []byte{}
	}
	return cbor.Marshal([]any{"Signature1", s.protectedRaw, externalAAD, s.Payload})
}

// Verify checks the signature with key. externalAAD may be nil.
func (s *Sign1) Verify(key *Key, externalAAD []byte) error {
	alg := s.Algorithm()
	if alg == 0 {
		return errors.New("cose: COSE_Sign1 without an alg header")
	}
	// RS1 is SHA-1, here only for TPM attestation statements. A message
	// must not be able to choose it for a key that is not marked for it.
	if alg == RS1 && key.Algorithm != RS1 {
		return fmt.Errorf("%w: RS1 with a key not marked for RS1", ErrUnsupported)
	}
	tbs, err := s.toBeSigned(externalAAD)
	if err != nil {
		return err
	}
	err = key.Verify(alg, tbs, s.Signature, Raw)
	if err == ErrVerification && len(s.protectedRaw) == 1 && s.protectedRaw[0] == 0xa0 {
		// An empty map may be sent as h'a0' while the signer signed the
		// zero-length form (RFC 9052 section 3; cose-wg sign-pass-01).
		alt := *s
		alt.protectedRaw = []byte{}
		tbs, _ = alt.toBeSigned(externalAAD)
		err = key.Verify(alg, tbs, s.Signature, Raw)
	}
	return err
}

// SignSign1 creates a COSE_Sign1 with alg in the protected header and
// returns its tagged encoding.
func SignSign1(signer crypto.Signer, alg int, payload, externalAAD []byte, extraProtected, unprotected map[any]any) ([]byte, error) {
	prot := map[any]any{1: alg}
	for k, v := range extraProtected {
		prot[k] = v
	}
	pr, err := cbor.Marshal(prot)
	if err != nil {
		return nil, err
	}
	s := &Sign1{Payload: payload, protectedRaw: pr}
	tbs, err := s.toBeSigned(externalAAD)
	if err != nil {
		return nil, err
	}
	sig, err := SignWith(signer, alg, tbs, Raw, nil)
	if err != nil {
		return nil, err
	}
	if unprotected == nil {
		unprotected = map[any]any{}
	}
	body, err := cbor.Marshal(sign1Array{Protected: pr, Unprotected: unprotected, Payload: payload, Signature: sig})
	if err != nil {
		return nil, err
	}
	return cbor.Marshal(cbor.RawTag{Number: 18, Content: body})
}
