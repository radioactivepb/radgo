package age

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

const x25519Label = "age-encryption.org/v1/X25519"

// An X25519Recipient encrypts to an X25519 public key, the
// "age1..." strings of age-keygen.
type X25519Recipient struct {
	pub *ecdh.PublicKey
}

// An X25519Identity decrypts files for an X25519Recipient: an
// "AGE-SECRET-KEY-1..." secret key.
type X25519Identity struct {
	priv *ecdh.PrivateKey
}

// GenerateX25519Identity makes a new random X25519 key pair.
func GenerateX25519Identity() (*X25519Identity, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &X25519Identity{priv: k}, nil
}

// ParseX25519Identity parses an "AGE-SECRET-KEY-1..." string.
func ParseX25519Identity(s string) (*X25519Identity, error) {
	hrp, data, err := bech32Decode(s)
	if err != nil {
		return nil, fmt.Errorf("age: malformed secret key: %w", err)
	}
	if hrp != "age-secret-key-" || strings.ToUpper(s) != s {
		return nil, errors.New("age: malformed secret key: not an AGE-SECRET-KEY-1 string")
	}
	k, err := ecdh.X25519().NewPrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("age: malformed secret key: %w", err)
	}
	return &X25519Identity{priv: k}, nil
}

// ParseX25519Recipient parses an "age1..." public key.
func ParseX25519Recipient(s string) (*X25519Recipient, error) {
	hrp, data, err := bech32Decode(s)
	if err != nil {
		return nil, fmt.Errorf("age: malformed recipient: %w", err)
	}
	if hrp != "age" || strings.ToLower(s) != s {
		return nil, fmt.Errorf("age: malformed recipient %q: not an age1 string", truncate(s))
	}
	k, err := ecdh.X25519().NewPublicKey(data)
	if err != nil {
		return nil, fmt.Errorf("age: malformed recipient: %w", err)
	}
	return &X25519Recipient{pub: k}, nil
}

// Recipient returns the public key of i.
func (i *X25519Identity) Recipient() *X25519Recipient {
	return &X25519Recipient{pub: i.priv.PublicKey()}
}

// String returns the "AGE-SECRET-KEY-1..." form of i.
func (i *X25519Identity) String() string {
	return strings.ToUpper(bech32Encode("age-secret-key-", i.priv.Bytes()))
}

// String returns the "age1..." form of r.
func (r *X25519Recipient) String() string {
	return bech32Encode("age", r.pub.Bytes())
}

// Wrap implements Recipient.
func (r *X25519Recipient) Wrap(fileKey []byte) ([]*Stanza, error) {
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	secret, err := eph.ECDH(r.pub)
	if err != nil {
		return nil, err
	}
	share := eph.PublicKey().Bytes()
	salt := append(append([]byte{}, share...), r.pub.Bytes()...)
	key, err := hkdf.Key(sha256.New, secret, salt, x25519Label, 32)
	if err != nil {
		return nil, err
	}
	return []*Stanza{{
		Type: "X25519",
		Args: []string{b64.EncodeToString(share)},
		Body: sealFileKey(key, fileKey),
	}}, nil
}

// Unwrap implements Identity. A malformed X25519 stanza is an error
// wrapping ErrInvalidHeader.
func (i *X25519Identity) Unwrap(stanzas []*Stanza) ([]byte, error) {
	for _, s := range stanzas {
		if s.Type != "X25519" {
			continue
		}
		if len(s.Args) != 1 {
			return nil, headerErr("X25519 stanza needs one argument")
		}
		share, err := decodeB64(s.Args[0])
		if err != nil || len(share) != 32 {
			return nil, headerErr("malformed X25519 share")
		}
		if len(s.Body) != fileKeyLen+16 {
			return nil, headerErr("X25519 stanza body is %d bytes", len(s.Body))
		}
		pub, err := ecdh.X25519().NewPublicKey(share)
		if err != nil {
			return nil, headerErr("malformed X25519 share")
		}
		secret, err := i.priv.ECDH(pub)
		if err != nil {
			// Low-order point: all-zero shared secret.
			return nil, headerErr("X25519 share is a low-order point")
		}
		salt := append(append([]byte{}, share...), i.priv.PublicKey().Bytes()...)
		key, err := hkdf.Key(sha256.New, secret, salt, x25519Label, 32)
		if err != nil {
			return nil, err
		}
		if fk, ok := openFileKey(key, s.Body); ok {
			return fk, nil
		}
	}
	return nil, ErrIncorrectIdentity
}

var zeroNonce [12]byte

func sealFileKey(key, fileKey []byte) []byte {
	return newAEAD(key).Seal(nil, zeroNonce[:], fileKey, nil)
}

func openFileKey(key, body []byte) ([]byte, bool) {
	fk, err := newAEAD(key).Open(nil, zeroNonce[:], body, nil)
	return fk, err == nil
}
