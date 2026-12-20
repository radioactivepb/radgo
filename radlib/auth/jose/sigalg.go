package jose

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"math/big"
)

// JWS algorithm names.
const (
	HS256   = "HS256"
	HS384   = "HS384"
	HS512   = "HS512"
	RS256   = "RS256"
	RS384   = "RS384"
	RS512   = "RS512"
	PS256   = "PS256"
	PS384   = "PS384"
	PS512   = "PS512"
	ES256   = "ES256"
	ES384   = "ES384"
	ES512   = "ES512"
	EdDSA   = "EdDSA"   // RFC 8037; Ed25519 keys only here
	Ed25519 = "Ed25519" // fully-specified name (RFC 9864)
)

// MinRSABits is the smallest RSA modulus accepted for signing, verifying
// and key management, from RFC 7518 sections 3.3 and 4.2. Moduli over
// 16384 bits are rejected too (ParseKey, signing, verifying and key
// management), so an attacker-supplied key cannot cost seconds of CPU.
const MinRSABits = 2048

// maxRSABits is the largest RSA modulus accepted (as crypto/cose.MaxRSABits).
const maxRSABits = 16384

type sigAlg struct {
	family string // "HS", "RS", "PS", "ES", "Ed"
	hash   crypto.Hash
	curve  elliptic.Curve
}

func lookupSigAlg(alg string) (sigAlg, bool) {
	switch alg {
	case HS256:
		return sigAlg{"HS", crypto.SHA256, nil}, true
	case HS384:
		return sigAlg{"HS", crypto.SHA384, nil}, true
	case HS512:
		return sigAlg{"HS", crypto.SHA512, nil}, true
	case RS256:
		return sigAlg{"RS", crypto.SHA256, nil}, true
	case RS384:
		return sigAlg{"RS", crypto.SHA384, nil}, true
	case RS512:
		return sigAlg{"RS", crypto.SHA512, nil}, true
	case PS256:
		return sigAlg{"PS", crypto.SHA256, nil}, true
	case PS384:
		return sigAlg{"PS", crypto.SHA384, nil}, true
	case PS512:
		return sigAlg{"PS", crypto.SHA512, nil}, true
	case ES256:
		return sigAlg{"ES", crypto.SHA256, elliptic.P256()}, true
	case ES384:
		return sigAlg{"ES", crypto.SHA384, elliptic.P384()}, true
	case ES512:
		return sigAlg{"ES", crypto.SHA512, elliptic.P521()}, true
	case EdDSA, Ed25519:
		return sigAlg{"Ed", 0, nil}, true
	}
	return sigAlg{}, false
}

// unwrapKey returns the Go key inside a *Key after checking that the JWK's
// own alg, use and key_ops allow the operation.
func unwrapKey(key any, alg, use, op string) (any, error) {
	k, ok := key.(*Key)
	if !ok {
		return key, nil
	}
	if k == nil {
		return nil, errors.New("jose: nil key")
	}
	if k.Algorithm != "" && k.Algorithm != alg {
		return nil, fmt.Errorf("jose: key is for %s, not %s", k.Algorithm, alg)
	}
	if k.Use != "" && k.Use != use {
		return nil, fmt.Errorf("jose: key use is %q, not %q", k.Use, use)
	}
	if len(k.KeyOps) > 0 {
		found := false
		for _, o := range k.KeyOps {
			if o == op {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("jose: key_ops does not allow %q", op)
		}
	}
	return k.Key, nil
}

func checkRSASize(pub *rsa.PublicKey) error {
	if pub.N.BitLen() < MinRSABits {
		return fmt.Errorf("jose: RSA key is %d bits; at least %d are required", pub.N.BitLen(), MinRSABits)
	}
	if pub.N.BitLen() > maxRSABits {
		return fmt.Errorf("jose: RSA key is %d bits; at most %d are allowed", pub.N.BitLen(), maxRSABits)
	}
	return nil
}

func hashOf(h crypto.Hash, data []byte) []byte {
	hh := h.New()
	hh.Write(data)
	return hh.Sum(nil)
}

// signBytes signs input with alg. key is a Go private key, a crypto.Signer
// or []byte for HMAC.
func signBytes(alg string, key any, input []byte, rnd io.Reader) ([]byte, error) {
	a, ok := lookupSigAlg(alg)
	if !ok {
		return nil, fmt.Errorf("jose: unsupported signature algorithm %q", alg)
	}
	key, err := unwrapKey(key, alg, "sig", "sign")
	if err != nil {
		return nil, err
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	if a.family == "HS" {
		k, ok := key.([]byte)
		if !ok {
			return nil, fmt.Errorf("jose: %s needs a []byte key, not %T", alg, key)
		}
		if len(k) < a.hash.Size() {
			return nil, fmt.Errorf("jose: %s key must be at least %d bytes", alg, a.hash.Size())
		}
		m := hmac.New(a.hash.New, k)
		m.Write(input)
		return m.Sum(nil), nil
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("jose: %s needs a private key, not %T", alg, key)
	}
	pub := signer.Public()
	switch a.family {
	case "RS", "PS":
		rp, ok := pub.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("jose: %s needs an RSA key, not %T", alg, pub)
		}
		if err := checkRSASize(rp); err != nil {
			return nil, err
		}
		var opts crypto.SignerOpts = a.hash
		if a.family == "PS" {
			opts = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: a.hash}
		}
		return signer.Sign(rnd, hashOf(a.hash, input), opts)
	case "ES":
		ep, ok := pub.(*ecdsa.PublicKey)
		if !ok || ep.Curve != a.curve {
			return nil, fmt.Errorf("jose: %s needs an ECDSA %s key", alg, a.curve.Params().Name)
		}
		der, err := signer.Sign(rnd, hashOf(a.hash, input), a.hash)
		if err != nil {
			return nil, err
		}
		var sig struct{ R, S *big.Int }
		if rest, err := asn1.Unmarshal(der, &sig); err != nil || len(rest) != 0 {
			return nil, errors.New("jose: signer returned a malformed ECDSA signature")
		}
		size := (a.curve.Params().BitSize + 7) / 8
		out := make([]byte, 2*size)
		sig.R.FillBytes(out[:size])
		sig.S.FillBytes(out[size:])
		return out, nil
	case "Ed":
		if _, ok := pub.(ed25519.PublicKey); !ok {
			return nil, fmt.Errorf("jose: %s needs an Ed25519 key, not %T", alg, pub)
		}
		return signer.Sign(rnd, input, crypto.Hash(0))
	}
	return nil, fmt.Errorf("jose: unsupported signature algorithm %q", alg)
}

// verifyBytes checks sig over input. key is a public key (private keys are
// accepted and reduced to their public half) or []byte for HMAC.
func verifyBytes(alg string, key any, input, sig []byte) error {
	a, ok := lookupSigAlg(alg)
	if !ok {
		return fmt.Errorf("jose: unsupported signature algorithm %q", alg)
	}
	key, err := unwrapKey(key, alg, "sig", "verify")
	if err != nil {
		return err
	}
	if s, ok := key.(crypto.Signer); ok && a.family != "HS" {
		key = s.Public()
	}
	switch a.family {
	case "HS":
		k, ok := key.([]byte)
		if !ok {
			return fmt.Errorf("jose: %s needs a []byte key, not %T", alg, key)
		}
		if len(k) < a.hash.Size() {
			return fmt.Errorf("jose: %s key must be at least %d bytes", alg, a.hash.Size())
		}
		m := hmac.New(a.hash.New, k)
		m.Write(input)
		if !hmac.Equal(m.Sum(nil), sig) {
			return ErrVerification
		}
		return nil
	case "RS", "PS":
		pub, ok := key.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("jose: %s needs an RSA key, not %T", alg, key)
		}
		if err := checkRSASize(pub); err != nil {
			return err
		}
		d := hashOf(a.hash, input)
		if a.family == "RS" {
			err = rsa.VerifyPKCS1v15(pub, a.hash, d, sig)
		} else {
			err = rsa.VerifyPSS(pub, a.hash, d, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: a.hash})
		}
		if err != nil {
			return ErrVerification
		}
		return nil
	case "ES":
		pub, ok := key.(*ecdsa.PublicKey)
		if !ok || pub.Curve != a.curve {
			return fmt.Errorf("jose: %s needs an ECDSA %s key", alg, a.curve.Params().Name)
		}
		size := (a.curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return ErrVerification
		}
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		if !ecdsa.Verify(pub, hashOf(a.hash, input), r, s) {
			return ErrVerification
		}
		return nil
	case "Ed":
		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return fmt.Errorf("jose: %s needs an Ed25519 key, not %T", alg, key)
		}
		if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, input, sig) {
			return ErrVerification
		}
		return nil
	}
	return fmt.Errorf("jose: unsupported signature algorithm %q", alg)
}

// ErrVerification is returned when a signature or authentication tag does
// not verify.
var ErrVerification = errors.New("jose: verification failed")
