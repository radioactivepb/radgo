package jose

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"strings"
)

// JWE key management algorithm names.
const (
	RSA1_5           = "RSA1_5"
	RSA_OAEP         = "RSA-OAEP"
	RSA_OAEP_256     = "RSA-OAEP-256"
	RSA_OAEP_384     = "RSA-OAEP-384"
	RSA_OAEP_512     = "RSA-OAEP-512"
	A128KW           = "A128KW"
	A192KW           = "A192KW"
	A256KW           = "A256KW"
	Direct           = "dir"
	ECDH_ES          = "ECDH-ES"
	ECDH_ES_A128KW   = "ECDH-ES+A128KW"
	ECDH_ES_A192KW   = "ECDH-ES+A192KW"
	ECDH_ES_A256KW   = "ECDH-ES+A256KW"
	A128GCMKW        = "A128GCMKW"
	A192GCMKW        = "A192GCMKW"
	A256GCMKW        = "A256GCMKW"
	PBES2_HS256_A128 = "PBES2-HS256+A128KW"
	PBES2_HS384_A192 = "PBES2-HS384+A192KW"
	PBES2_HS512_A256 = "PBES2-HS512+A256KW"
)

// JWE content encryption algorithm names.
const (
	A128CBC_HS256 = "A128CBC-HS256"
	A192CBC_HS384 = "A192CBC-HS384"
	A256CBC_HS512 = "A256CBC-HS512"
	A128GCM       = "A128GCM"
	A192GCM       = "A192GCM"
	A256GCM       = "A256GCM"
)

// DefaultPBES2Count is the PBES2 iteration count used when a Recipient
// does not give one.
const DefaultPBES2Count = 600000

// DefaultMaxPBES2Count is the largest "p2c" Decrypt accepts when
// DecryptOptions.MaxPBES2Count is zero, so a token cannot make the
// receiver spend unbounded time.
const DefaultMaxPBES2Count = 1200000

// DefaultMaxPBES2Total is the most PBES2 iterations, summed over every
// derivation, that one Decrypt runs when DecryptOptions.MaxPBES2Total and
// MaxPBES2Count are both zero: two derivations at DefaultMaxPBES2Count,
// or four at DefaultPBES2Count.
const DefaultMaxPBES2Total = 2 * DefaultMaxPBES2Count

// DefaultMaxRecipients is the most recipients a JWE may have for
// Decrypt when DecryptOptions.MaxRecipients is zero.
const DefaultMaxRecipients = 16

// ErrTooLarge is wrapped by the error Decrypt returns when a token goes
// over one of the limits in DecryptOptions: a PBES2 count over
// MaxPBES2Count, PBES2 iterations over MaxPBES2Total, more recipients
// than MaxRecipients, more candidate keys for a recipient than
// MaxCandidateKeys, or a decompressed plaintext over MaxDecompressed.
// Verify wraps it too for a JWS with more signatures than
// VerifyOptions.MaxSignatures or more candidate keys for a signature
// than VerifyOptions.MaxCandidateKeys.
var ErrTooLarge = errors.New("jose: too large")

// DefaultMaxDecompressed limits the size of "zip": "DEF" plaintext, in
// bytes, when DecryptOptions.MaxDecompressed is zero.
const DefaultMaxDecompressed = 16 << 20

type contentAlg struct {
	keyLen int  // CEK length
	cbc    bool // AES-CBC + HMAC (else GCM)
	hash   crypto.Hash
}

func lookupContentAlg(enc string) (contentAlg, bool) {
	switch enc {
	case A128CBC_HS256:
		return contentAlg{32, true, crypto.SHA256}, true
	case A192CBC_HS384:
		return contentAlg{48, true, crypto.SHA384}, true
	case A256CBC_HS512:
		return contentAlg{64, true, crypto.SHA512}, true
	case A128GCM:
		return contentAlg{16, false, 0}, true
	case A192GCM:
		return contentAlg{24, false, 0}, true
	case A256GCM:
		return contentAlg{32, false, 0}, true
	}
	return contentAlg{}, false
}

func (c contentAlg) ivLen() int {
	if c.cbc {
		return 16
	}
	return 12
}

func (c contentAlg) seal(cek, iv, plaintext, aad []byte) (ct, tag []byte, err error) {
	if len(cek) != c.keyLen {
		return nil, nil, errors.New("jose: content encryption key has the wrong length")
	}
	if len(iv) != c.ivLen() {
		return nil, nil, errors.New("jose: IV has the wrong length")
	}
	if !c.cbc {
		block, err := aes.NewCipher(cek)
		if err != nil {
			return nil, nil, err
		}
		g, err := cipher.NewGCM(block)
		if err != nil {
			return nil, nil, err
		}
		out := g.Seal(nil, iv, plaintext, aad)
		return out[:len(out)-16], out[len(out)-16:], nil
	}
	half := c.keyLen / 2
	block, err := aes.NewCipher(cek[half:])
	if err != nil {
		return nil, nil, err
	}
	pad := 16 - len(plaintext)%16
	buf := make([]byte, len(plaintext)+pad)
	copy(buf, plaintext)
	for i := len(plaintext); i < len(buf); i++ {
		buf[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(buf, buf)
	return buf, c.cbcTag(cek[:half], aad, iv, buf), nil
}

func (c contentAlg) cbcTag(macKey, aad, iv, ct []byte) []byte {
	m := hmac.New(c.hash.New, macKey)
	m.Write(aad)
	m.Write(iv)
	m.Write(ct)
	var al [8]byte
	binary.BigEndian.PutUint64(al[:], uint64(len(aad))*8)
	m.Write(al[:])
	return m.Sum(nil)[:c.keyLen/2]
}

func (c contentAlg) open(cek, iv, ct, tag, aad []byte) ([]byte, error) {
	if len(cek) != c.keyLen || len(iv) != c.ivLen() {
		return nil, ErrVerification
	}
	if !c.cbc {
		if len(tag) != 16 {
			return nil, ErrVerification
		}
		block, err := aes.NewCipher(cek)
		if err != nil {
			return nil, err
		}
		g, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		pt, err := g.Open(nil, iv, append(append([]byte(nil), ct...), tag...), aad)
		if err != nil {
			return nil, ErrVerification
		}
		return pt, nil
	}
	half := c.keyLen / 2
	if subtle.ConstantTimeCompare(c.cbcTag(cek[:half], aad, iv, ct), tag) != 1 {
		return nil, ErrVerification
	}
	if len(ct) == 0 || len(ct)%16 != 0 {
		return nil, ErrVerification
	}
	block, err := aes.NewCipher(cek[half:])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(buf, ct)
	pad := int(buf[len(buf)-1])
	if pad == 0 || pad > 16 {
		return nil, ErrVerification
	}
	for _, b := range buf[len(buf)-pad:] {
		if int(b) != pad {
			return nil, ErrVerification
		}
	}
	return buf[:len(buf)-pad], nil
}

// keyAlg describes a key management algorithm.
type keyAlg struct {
	kind    string // "rsa15", "oaep", "kw", "dir", "ecdh", "gcmkw", "pbes2"
	hash    crypto.Hash
	kwBytes int // AES key size for kw/gcmkw/pbes2/ecdh+kw; 0 for ECDH-ES direct
}

func lookupKeyAlg(alg string) (keyAlg, bool) {
	switch alg {
	case RSA1_5:
		return keyAlg{"rsa15", 0, 0}, true
	case RSA_OAEP:
		return keyAlg{"oaep", crypto.SHA1, 0}, true
	case RSA_OAEP_256:
		return keyAlg{"oaep", crypto.SHA256, 0}, true
	case RSA_OAEP_384:
		return keyAlg{"oaep", crypto.SHA384, 0}, true
	case RSA_OAEP_512:
		return keyAlg{"oaep", crypto.SHA512, 0}, true
	case A128KW:
		return keyAlg{"kw", 0, 16}, true
	case A192KW:
		return keyAlg{"kw", 0, 24}, true
	case A256KW:
		return keyAlg{"kw", 0, 32}, true
	case Direct:
		return keyAlg{"dir", 0, 0}, true
	case ECDH_ES:
		return keyAlg{"ecdh", 0, 0}, true
	case ECDH_ES_A128KW:
		return keyAlg{"ecdh", 0, 16}, true
	case ECDH_ES_A192KW:
		return keyAlg{"ecdh", 0, 24}, true
	case ECDH_ES_A256KW:
		return keyAlg{"ecdh", 0, 32}, true
	case A128GCMKW:
		return keyAlg{"gcmkw", 0, 16}, true
	case A192GCMKW:
		return keyAlg{"gcmkw", 0, 24}, true
	case A256GCMKW:
		return keyAlg{"gcmkw", 0, 32}, true
	case PBES2_HS256_A128:
		return keyAlg{"pbes2", crypto.SHA256, 16}, true
	case PBES2_HS384_A192:
		return keyAlg{"pbes2", crypto.SHA384, 24}, true
	case PBES2_HS512_A256:
		return keyAlg{"pbes2", crypto.SHA512, 32}, true
	}
	return keyAlg{}, false
}

// direct reports whether the algorithm determines the CEK itself, which
// allows only one recipient and no encrypted key.
func (k keyAlg) direct() bool { return k.kind == "dir" || k.kind == "ecdh" && k.kwBytes == 0 }

func encKeyFits(alg string, key any) bool {
	a, ok := lookupKeyAlg(alg)
	if !ok {
		return false
	}
	if k, ok := key.(*Key); ok {
		if k == nil {
			return false
		}
		// A "dir" key's JWK alg names the content encryption instead.
		if k.Algorithm != "" && k.Algorithm != alg && a.kind != "dir" {
			return false
		}
		if k.Use != "" && k.Use != "enc" {
			return false
		}
	}
	switch a.kind {
	case "rsa15", "oaep":
		return isRSA(key)
	case "ecdh":
		return ecdhCurveOf(key) != nil
	case "kw", "gcmkw":
		b, ok := symKey(key)
		return ok && len(b) == a.kwBytes
	case "dir", "pbes2":
		_, ok := symKey(key)
		return ok
	}
	return false
}

func symKey(key any) ([]byte, bool) {
	switch k := goKey(key).(type) {
	case []byte:
		return k, true
	case string:
		return []byte(k), true
	}
	return nil, false
}

// JWE is a JSON Web Encryption object.
type JWE struct {
	// Protected is the integrity-protected header (nil if none).
	Protected *Header
	// Unprotected is the shared unprotected header (JSON serialization).
	Unprotected *Header
	// Recipients holds the per-recipient data.
	Recipients []JWERecipient

	protectedB64 string
	rawProtected rawHeader
	rawShared    rawHeader
	aad          []byte // JWE AAD (JSON serialization only)
	iv, ct, tag  []byte
}

// JWERecipient is one recipient of a JWE.
type JWERecipient struct {
	// Header is the per-recipient unprotected header (nil if none).
	Header       *Header
	raw          rawHeader
	encryptedKey []byte
}

// Recipient describes a recipient to encrypt to.
type Recipient struct {
	// Algorithm is the key management "alg", such as ECDH-ES+A256KW.
	Algorithm string
	// Key is the recipient's public key (*Key, *rsa.PublicKey,
	// *ecdsa.PublicKey, *ecdh.PublicKey for X25519), a []byte symmetric key
	// for AES key wrap and "dir", or the password ([]byte or string) for
	// PBES2.
	Key any
	// Header holds per-recipient unprotected header members. With one
	// recipient and no Header, the algorithm parameters go into the
	// protected header, which is what the compact serialization needs.
	Header *Header
	// PBES2Count is the PBES2 iteration count (default DefaultPBES2Count).
	PBES2Count int
}

// EncryptOptions control Encrypt.
type EncryptOptions struct {
	// Encryption is the content encryption "enc", such as A256GCM. It is
	// required.
	Encryption string
	// Compress deflates the plaintext first ("zip": "DEF").
	Compress bool
	// Protected and Unprotected hold extra shared header members.
	Protected   *Header
	Unprotected *Header
	// AAD is additional authenticated data (JSON serialization only).
	// An empty AAD is the same as none: RFC 7516 section 7.2.1 leaves
	// the "aad" member out when the JWE AAD is empty.
	AAD []byte
	// Rand is the randomness source; nil means crypto/rand.
	Rand io.Reader

	hooks *encHooks
}

// encHooks fix otherwise random values, for test vectors.
type encHooks struct {
	cek, iv     []byte
	epk         *ecdh.PrivateKey
	gcmkwIV     []byte
	p2s         []byte
	protectedJS []byte
}

// Encrypt encrypts plaintext to the recipients. opts is required, because
// opts.Encryption names the content encryption; a nil opts is an error.
// Encrypt does not modify opts.
func Encrypt(plaintext []byte, opts *EncryptOptions, recipients ...Recipient) (*JWE, error) {
	if opts == nil {
		return nil, errors.New("jose: nil EncryptOptions")
	}
	if len(recipients) == 0 {
		return nil, errors.New("jose: no recipients")
	}
	ca, ok := lookupContentAlg(opts.Encryption)
	if !ok {
		return nil, fmt.Errorf("jose: unsupported content encryption %q", opts.Encryption)
	}
	rnd := opts.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	h := opts.hooks
	if h == nil {
		h = &encHooks{}
	}
	prot := Header{}
	if opts.Protected != nil {
		prot = *opts.Protected
	}
	prot.Encryption = opts.Encryption
	if opts.Compress {
		prot.Compression = "DEF"
	}
	single := len(recipients) == 1 && recipients[0].Header == nil

	j := &JWE{}
	var cek []byte
	for i, r := range recipients {
		ka, ok := lookupKeyAlg(r.Algorithm)
		if !ok {
			return nil, fmt.Errorf("jose: unsupported key management algorithm %q", r.Algorithm)
		}
		if ka.direct() && len(recipients) > 1 {
			return nil, fmt.Errorf("jose: %s allows only one recipient", r.Algorithm)
		}
		if !encKeyFits(r.Algorithm, r.Key) {
			return nil, fmt.Errorf("jose: key does not fit %s", r.Algorithm)
		}
		op := "wrapKey"
		if ka.kind == "ecdh" || ka.kind == "dir" {
			op = "deriveKey"
		}
		if _, err := unwrapKey(r.Key, r.Algorithm, "enc", op); err != nil && ka.kind != "dir" {
			return nil, err
		}
		params := Header{Algorithm: r.Algorithm}
		if k, ok := r.Key.(*Key); ok && k.KeyID != "" {
			params.KeyID = k.KeyID
		}
		if i == 0 {
			// The first recipient may fix the CEK (dir, ECDH-ES).
			switch {
			case ka.kind == "dir":
				k, _ := symKey(r.Key)
				if len(k) != ca.keyLen {
					return nil, fmt.Errorf("jose: dir key must be %d bytes for %s", ca.keyLen, opts.Encryption)
				}
				cek = append([]byte(nil), k...)
			case h.cek != nil:
				cek = h.cek
			default:
				cek = make([]byte, ca.keyLen)
				if _, err := io.ReadFull(rnd, cek); err != nil {
					return nil, err
				}
			}
		}
		var ek []byte
		var err error
		switch ka.kind {
		case "dir":
		case "rsa15", "oaep":
			pub, ok := goKey(r.Key).(*rsa.PublicKey)
			if !ok {
				pub, ok = toRSAPublic(r.Key)
				if !ok {
					return nil, errors.New("jose: RSA key management needs an RSA public key")
				}
			}
			if err := checkRSASize(pub); err != nil {
				return nil, err
			}
			if ka.kind == "rsa15" {
				ek, err = rsa.EncryptPKCS1v15(rnd, pub, cek)
			} else {
				ek, err = rsa.EncryptOAEP(ka.hash.New(), rnd, pub, cek, nil)
			}
		case "kw":
			kek, _ := symKey(r.Key)
			ek, err = aesKeyWrap(kek, cek)
		case "gcmkw":
			kek, _ := symKey(r.Key)
			iv := h.gcmkwIV
			if iv == nil {
				iv = make([]byte, 12)
				if _, err := io.ReadFull(rnd, iv); err != nil {
					return nil, err
				}
			}
			var tag []byte
			ek, tag, err = contentAlg{len(kek), false, 0}.seal(kek, iv, cek, nil)
			params.IV, params.Tag = iv, tag
		case "pbes2":
			pw, _ := symKey(r.Key)
			count := r.PBES2Count
			if count == 0 {
				count = DefaultPBES2Count
			}
			salt := h.p2s
			if salt == nil {
				salt = make([]byte, 16)
				if _, err := io.ReadFull(rnd, salt); err != nil {
					return nil, err
				}
			}
			kek, err2 := pbes2Key(r.Algorithm, ka, pw, salt, count)
			if err2 != nil {
				return nil, err2
			}
			params.P2S, params.P2C = salt, count
			ek, err = aesKeyWrap(kek, cek)
		case "ecdh":
			pub, err2 := toECDHPublic(r.Key)
			if err2 != nil {
				return nil, err2
			}
			eph := h.epk
			if eph == nil {
				if eph, err2 = pub.Curve().GenerateKey(rnd); err2 != nil {
					return nil, err2
				}
			}
			if eph.Curve() != pub.Curve() {
				return nil, errors.New("jose: ephemeral key curve mismatch")
			}
			z, err2 := eph.ECDH(pub)
			if err2 != nil {
				return nil, err2
			}
			epk, err2 := ecdhPublicToKey(eph.PublicKey())
			if err2 != nil {
				return nil, err2
			}
			params.EPK = epk
			apu, apv := prot.APU, prot.APV
			if r.Header != nil {
				if r.Header.APU != nil {
					apu = r.Header.APU
				}
				if r.Header.APV != nil {
					apv = r.Header.APV
				}
			}
			if ka.kwBytes == 0 {
				cek = concatKDF(z, opts.Encryption, apu, apv, ca.keyLen)
			} else {
				kek := concatKDF(z, r.Algorithm, apu, apv, ka.kwBytes)
				ek, err = aesKeyWrap(kek, cek)
			}
		}
		if err != nil {
			return nil, err
		}
		rec := JWERecipient{encryptedKey: ek}
		if single {
			// Algorithm parameters go into the protected header.
			prot.Algorithm = params.Algorithm
			if prot.KeyID == "" {
				prot.KeyID = params.KeyID
			}
			prot.EPK, prot.IV, prot.Tag, prot.P2S, prot.P2C = params.EPK, params.IV, params.Tag, params.P2S, params.P2C
		} else {
			rh := Header{}
			if r.Header != nil {
				rh = *r.Header
			}
			rh.Algorithm = params.Algorithm
			if rh.KeyID == "" {
				rh.KeyID = params.KeyID
			}
			rh.EPK, rh.IV, rh.Tag, rh.P2S, rh.P2C = params.EPK, params.IV, params.Tag, params.P2S, params.P2C
			raw, err := rh.raw()
			if err != nil {
				return nil, err
			}
			rec.raw = raw
			rec.Header, _ = raw.decode()
		}
		j.Recipients = append(j.Recipients, rec)
	}

	rp, err := prot.raw()
	if err != nil {
		return nil, err
	}
	rs, err := opts.Unprotected.raw()
	if err != nil {
		return nil, err
	}
	for _, r := range j.Recipients {
		if _, err := mergeHeaders(rp, rs, r.raw); err != nil {
			return nil, err
		}
	}
	pj := h.protectedJS
	if pj == nil {
		if pj, err = json.Marshal(rp); err != nil {
			return nil, err
		}
	}
	j.protectedB64 = b64Encode(pj)
	if j.rawProtected, err = parseProtected(j.protectedB64); err != nil {
		return nil, err
	}
	j.Protected, _ = j.rawProtected.decode()
	if len(rs) > 0 {
		j.rawShared = rs
		j.Unprotected, _ = rs.decode()
	}
	if len(opts.AAD) > 0 {
		// An empty, non-nil AAD was authenticated as protected + "." but
		// could not be written, so the token did not decrypt after a
		// JSON round trip (#531).
		j.aad = opts.AAD
	}

	pt := plaintext
	if opts.Compress {
		var b bytes.Buffer
		w, _ := flate.NewWriter(&b, flate.BestCompression)
		w.Write(plaintext)
		w.Close()
		pt = b.Bytes()
	}
	j.iv = h.iv
	if j.iv == nil {
		j.iv = make([]byte, ca.ivLen())
		if _, err := io.ReadFull(rnd, j.iv); err != nil {
			return nil, err
		}
	}
	j.ct, j.tag, err = ca.seal(cek, j.iv, pt, j.fullAAD())
	if err != nil {
		return nil, err
	}
	return j, nil
}

func toRSAPublic(key any) (*rsa.PublicKey, bool) {
	switch k := goKey(key).(type) {
	case *rsa.PublicKey:
		return k, true
	case *rsa.PrivateKey:
		return &k.PublicKey, true
	}
	return nil, false
}

func ecdhPublicToKey(pub *ecdh.PublicKey) (*Key, error) {
	if pub.Curve() == ecdh.X25519() {
		return &Key{Key: pub}, nil
	}
	b := pub.Bytes()
	size := (len(b) - 1) / 2
	var crv string
	switch pub.Curve() {
	case ecdh.P256():
		crv = "P-256"
	case ecdh.P384():
		crv = "P-384"
	case ecdh.P521():
		crv = "P-521"
	default:
		return nil, ErrUnsupportedKey
	}
	m := map[string]string{"kty": "EC", "crv": crv, "x": b64Encode(b[1 : 1+size]), "y": b64Encode(b[1+size:])}
	j, _ := json.Marshal(m)
	return ParseKey(j)
}

// pbes2Derive is the PBES2 key derivation Decrypt uses. Tests replace it
// to count derivations without running PBKDF2.
var pbes2Derive = pbes2Key

func pbes2Key(alg string, ka keyAlg, password, salt []byte, count int) ([]byte, error) {
	full := append(append([]byte(alg), 0), salt...)
	var h func() hash.Hash = ka.hash.New
	return pbkdf2.Key(h, string(password), full, count, ka.kwBytes)
}

// fullAAD is the AAD input to content encryption (RFC 7516 section 5.1
// step 14).
func (j *JWE) fullAAD() []byte {
	if j.aad == nil {
		return []byte(j.protectedB64)
	}
	return []byte(j.protectedB64 + "." + b64Encode(j.aad))
}

// EncryptCompact encrypts plaintext to one recipient and returns the
// compact serialization. protected may be nil.
func EncryptCompact(plaintext []byte, alg, enc string, key any, protected *Header) (string, error) {
	j, err := Encrypt(plaintext, &EncryptOptions{Encryption: enc, Protected: protected}, Recipient{Algorithm: alg, Key: key})
	if err != nil {
		return "", err
	}
	return j.Compact()
}

// Compact returns the JWE compact serialization. It needs exactly one
// recipient, no unprotected headers and no AAD.
func (j *JWE) Compact() (string, error) {
	if len(j.Recipients) != 1 || len(j.Recipients[0].raw) > 0 || len(j.rawShared) > 0 || j.aad != nil {
		return "", errors.New("jose: JWE cannot use the compact serialization")
	}
	return strings.Join([]string{
		j.protectedB64,
		b64Encode(j.Recipients[0].encryptedKey),
		b64Encode(j.iv),
		b64Encode(j.ct),
		b64Encode(j.tag),
	}, "."), nil
}

type jsonRecipient struct {
	Header       json.RawMessage `json:"header,omitempty"`
	EncryptedKey string          `json:"encrypted_key,omitempty"`
}

func (r *JWERecipient) json() (jsonRecipient, error) {
	out := jsonRecipient{}
	if len(r.encryptedKey) > 0 {
		out.EncryptedKey = b64Encode(r.encryptedKey)
	}
	if len(r.raw) > 0 {
		b, err := json.Marshal(r.raw)
		if err != nil {
			return out, err
		}
		out.Header = b
	}
	return out, nil
}

type jsonJWE struct {
	Protected   string          `json:"protected,omitempty"`
	Unprotected json.RawMessage `json:"unprotected,omitempty"`
	Recipients  []jsonRecipient `json:"recipients,omitempty"`
	jsonRecipient
	// AAD is a pointer so that the "aad":"" of a parsed token is written
	// back: such a token was authenticated with it.
	AAD        *string `json:"aad,omitempty"`
	IV         string  `json:"iv,omitempty"`
	Ciphertext string  `json:"ciphertext"`
	Tag        string  `json:"tag,omitempty"`
}

func (j *JWE) jsonBase() (jsonJWE, error) {
	out := jsonJWE{Protected: j.protectedB64, IV: b64Encode(j.iv), Ciphertext: b64Encode(j.ct), Tag: b64Encode(j.tag)}
	if j.aad != nil {
		aad := b64Encode(j.aad)
		out.AAD = &aad
	}
	if len(j.rawShared) > 0 {
		b, err := json.Marshal(j.rawShared)
		if err != nil {
			return out, err
		}
		out.Unprotected = b
	}
	return out, nil
}

// MarshalJSON returns the general JWE JSON serialization.
func (j *JWE) MarshalJSON() ([]byte, error) {
	out, err := j.jsonBase()
	if err != nil {
		return nil, err
	}
	for i := range j.Recipients {
		r, err := j.Recipients[i].json()
		if err != nil {
			return nil, err
		}
		out.Recipients = append(out.Recipients, r)
	}
	return json.Marshal(out)
}

// FlattenedJSON returns the flattened JWE JSON serialization, for a JWE
// with one recipient.
func (j *JWE) FlattenedJSON() ([]byte, error) {
	if len(j.Recipients) != 1 {
		return nil, errors.New("jose: flattened serialization needs exactly one recipient")
	}
	out, err := j.jsonBase()
	if err != nil {
		return nil, err
	}
	if out.jsonRecipient, err = j.Recipients[0].json(); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// ParseJWE parses a JWE in compact, general JSON or flattened JSON
// serialization.
func ParseJWE(data []byte) (*JWE, error) {
	t := bytes.TrimSpace(data)
	if len(t) > 0 && t[0] == '{' {
		return parseJWEJSON(t)
	}
	parts := strings.Split(string(t), ".")
	if len(parts) != 5 {
		if len(parts) == 3 {
			return nil, errors.New("jose: input is a JWS, not a JWE")
		}
		return nil, errors.New("jose: compact JWE must have five parts")
	}
	if parts[0] == "" {
		return nil, errors.New("jose: compact JWE without a protected header")
	}
	j := &JWE{protectedB64: parts[0]}
	var bins [4][]byte
	for i := 1; i < 5; i++ {
		b, err := b64Decode(parts[i])
		if err != nil {
			return nil, fmt.Errorf("jose: JWE part %d: %w", i+1, err)
		}
		bins[i-1] = b
	}
	j.iv, j.ct, j.tag = bins[1], bins[2], bins[3]
	j.Recipients = []JWERecipient{{encryptedKey: bins[0]}}
	return j, j.finishParse()
}

func parseJWEJSON(data []byte) (*JWE, error) {
	m, err := parseObject(data)
	if err != nil {
		return nil, err
	}
	str := func(o map[string]json.RawMessage, name string) (string, bool, error) {
		raw, ok := o[name]
		if !ok {
			return "", false, nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", true, fmt.Errorf("jose: JWE %q is not a string", name)
		}
		return s, true, nil
	}
	bin := func(o map[string]json.RawMessage, name string) ([]byte, bool, error) {
		s, ok, err := str(o, name)
		if err != nil || !ok {
			return nil, ok, err
		}
		b, err := b64Decode(s)
		if err != nil {
			return nil, true, fmt.Errorf("jose: JWE %q: %w", name, err)
		}
		return b, true, nil
	}
	obj := func(o map[string]json.RawMessage, name string) (rawHeader, error) {
		raw, ok := o[name]
		if !ok {
			return nil, nil
		}
		hm, err := parseObject(raw)
		if err != nil {
			return nil, fmt.Errorf("jose: JWE %q: %w", name, err)
		}
		return rawHeader(hm), nil
	}
	j := &JWE{}
	if j.protectedB64, _, err = str(m, "protected"); err != nil {
		return nil, err
	}
	if j.rawShared, err = obj(m, "unprotected"); err != nil {
		return nil, err
	}
	var ok bool
	if j.aad, ok, err = bin(m, "aad"); err != nil {
		return nil, err
	} else if ok && j.aad == nil {
		j.aad = []byte{}
	}
	if j.iv, _, err = bin(m, "iv"); err != nil {
		return nil, err
	}
	var hasCT bool
	if j.ct, hasCT, err = bin(m, "ciphertext"); err != nil {
		return nil, err
	}
	if !hasCT {
		return nil, errors.New(`jose: JWE without "ciphertext"`)
	}
	if j.tag, _, err = bin(m, "tag"); err != nil {
		return nil, err
	}
	parseRec := func(o map[string]json.RawMessage) (JWERecipient, error) {
		r := JWERecipient{}
		var err error
		if r.raw, err = obj(o, "header"); err != nil {
			return r, err
		}
		if r.encryptedKey, _, err = bin(o, "encrypted_key"); err != nil {
			return r, err
		}
		return r, nil
	}
	if raw, ok := m["recipients"]; ok {
		if _, flat := m["encrypted_key"]; flat {
			return nil, errors.New(`jose: JWE mixes "recipients" with flattened members`)
		}
		if _, flat := m["header"]; flat {
			return nil, errors.New(`jose: JWE mixes "recipients" with flattened members`)
		}
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
			return nil, errors.New(`jose: JWE "recipients" is not a non-empty array`)
		}
		for _, lr := range list {
			o, err := parseObject(lr)
			if err != nil {
				return nil, err
			}
			r, err := parseRec(o)
			if err != nil {
				return nil, err
			}
			j.Recipients = append(j.Recipients, r)
		}
	} else {
		r, err := parseRec(m)
		if err != nil {
			return nil, err
		}
		j.Recipients = []JWERecipient{r}
	}
	return j, j.finishParse()
}

func (j *JWE) finishParse() error {
	var err error
	if j.rawProtected, err = parseProtected(j.protectedB64); err != nil {
		return err
	}
	if len(j.rawProtected) > 0 {
		if j.Protected, err = j.rawProtected.decode(); err != nil {
			return err
		}
	}
	if len(j.rawShared) > 0 {
		if j.Unprotected, err = j.rawShared.decode(); err != nil {
			return err
		}
	}
	for i := range j.Recipients {
		r := &j.Recipients[i]
		all, err := mergeHeaders(j.rawProtected, j.rawShared, r.raw)
		if err != nil {
			return err
		}
		if _, err := all.decode(); err != nil {
			return err
		}
		if len(r.raw) > 0 {
			r.Header, _ = r.raw.decode()
		}
	}
	if j.Protected != nil {
		if _, inShared := j.rawShared["zip"]; inShared {
			return errors.New(`jose: "zip" must be in the protected header`)
		}
	}
	for _, r := range j.Recipients {
		if _, ok := r.raw["zip"]; ok {
			return errors.New(`jose: "zip" must be in the protected header`)
		}
	}
	if _, ok := j.rawShared["zip"]; ok {
		return errors.New(`jose: "zip" must be in the protected header`)
	}
	return nil
}

// Header returns the merged header for recipient i.
func (j *JWE) Header(i int) *Header {
	if i < 0 || i >= len(j.Recipients) {
		return nil
	}
	m, err := mergeHeaders(j.rawProtected, j.rawShared, j.Recipients[i].raw)
	if err != nil {
		return nil
	}
	h, _ := m.decode()
	return h
}

// DecryptOptions control Decrypt.
type DecryptOptions struct {
	// KeyAlgorithms lists the accepted key management "alg" values.
	// Required.
	KeyAlgorithms []string
	// ContentEncryption lists the accepted "enc" values; empty means all
	// supported ones.
	ContentEncryption []string
	// Critical lists understood "crit" extensions.
	Critical []string
	// MaxPBES2Count caps "p2c", the PBES2 iteration count. Zero means
	// DefaultMaxPBES2Count. A negative value means no cap, for trusted
	// senders only: the key is derived before the token can be
	// authenticated, so anyone can send a token whose "p2c" (up to
	// math.MaxInt) makes Decrypt run PBKDF2 for hours or longer, and
	// one derivation cannot be cancelled, even by DecryptContext. That
	// is a denial of service on the CPU, without knowing the password.
	MaxPBES2Count int
	// MaxPBES2Total caps the PBES2 iterations one Decrypt runs, summed
	// over every derivation it tries (one per PBES2 recipient and
	// candidate key). MaxPBES2Count alone caps one derivation, so without
	// this a JSON JWE with many PBES2 recipients would make Decrypt run
	// PBKDF2 once for each of them, before anything is authenticated.
	// Zero means twice the per-derivation cap: DefaultMaxPBES2Total when
	// MaxPBES2Count is zero, 2*MaxPBES2Count when it is positive, and no
	// limit when it is negative. A negative value means no limit, for
	// trusted senders only, with the same denial-of-service risk as a
	// negative MaxPBES2Count, multiplied by the number of recipients.
	// When the total is spent, Decrypt skips each further PBES2
	// recipient whose count no longer fits, still tries the others, and
	// fails with a PBES2 limit error if none of them opens the token.
	MaxPBES2Total int
	// MaxRecipients caps the number of recipients a JWE may have. Zero
	// means DefaultMaxRecipients. Decrypt refuses a JWE with more, before
	// any key work: each recipient it tries can cost an RSA or ECDH
	// private-key operation and a pass over the whole ciphertext, so a
	// large JSON JWE with many recipients would otherwise make one
	// Decrypt do that work thousands of times. A negative value means no
	// limit, for trusted senders only. Compact tokens always have one
	// recipient.
	MaxRecipients int
	// MaxCandidateKeys caps the number of keys Decrypt tries for one
	// recipient. Zero means DefaultMaxCandidateKeys. A *KeySet key (given
	// directly or returned by a key function) yields every key whose type
	// fits the "alg" when the header has no "kid", or every key with that
	// "kid" otherwise; each one costs a private-key operation (an RSA
	// decryption or an ECDH agreement, or a PBKDF2 run) before the token
	// is authenticated, so a large set and a token without a "kid" would
	// otherwise multiply the work, once more for each recipient. The key
	// function is still called first (so a JWKS fetch can happen); then,
	// when more keys fit, that recipient is skipped before any of them is
	// tried, with an error wrapping ErrTooLarge. The error is returned
	// when no other recipient opens the token and it was the last
	// recipient tried (always, for a compact token). Give keys a "kid" or
	// raise the limit. A negative value means no limit.
	MaxCandidateKeys int
	// MaxDecompressed caps the plaintext size of compressed ("zip":
	// "DEF") content, in bytes. Zero means DefaultMaxDecompressed. A
	// negative value means no limit, for trusted senders only:
	// decompression runs after the content is authenticated, but anyone
	// who has the public key of an asymmetric recipient can make a valid
	// token, and a token of a few kilobytes can then inflate to
	// gigabytes and use up memory.
	MaxDecompressed int64
}

// Decrypt decrypts the JWE for the first recipient that key can open and
// returns the plaintext and that recipient's merged header.
//
// key is a *Key, *KeySet (keys are tried by "kid" when the header has
// one, else every key whose type fits; at most
// DecryptOptions.MaxCandidateKeys of them), KeyFunc, KeyFuncContext
// (called with context.Background()), private key (*rsa.PrivateKey,
// *ecdsa.PrivateKey, *ecdh.PrivateKey, or an RSA crypto.Decrypter), a
// []byte symmetric key, or a []byte/string password for PBES2.
//
// Decrypt is DecryptContext with context.Background().
func (j *JWE) Decrypt(key any, opts *DecryptOptions) ([]byte, *Header, error) {
	return j.DecryptContext(context.Background(), key, opts)
}

// DecryptContext is Decrypt with a context. A KeyFuncContext key is
// called with ctx. ctx is checked before each recipient and each
// candidate key is tried; once it is done, DecryptContext stops and
// returns an error wrapping ctx.Err(). One key derivation (a PBKDF2 run,
// for example) is not interrupted, so the DecryptOptions limits still
// bound the work between checks.
func (j *JWE) DecryptContext(ctx context.Context, key any, opts *DecryptOptions) ([]byte, *Header, error) {
	if opts == nil || len(opts.KeyAlgorithms) == 0 {
		return nil, nil, errors.New("jose: DecryptOptions.KeyAlgorithms is required")
	}
	if max := opts.MaxRecipients; max >= 0 {
		if max == 0 {
			max = DefaultMaxRecipients
		}
		if len(j.Recipients) > max {
			return nil, nil, fmt.Errorf("%w: JWE has %d recipients, more than %d", ErrTooLarge, len(j.Recipients), max)
		}
	}
	budget := newPBES2Budget(opts)
	lastErr := error(ErrVerification)
	for i := range j.Recipients {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("jose: decrypt: %w", err)
		}
		all, _ := mergeHeaders(j.rawProtected, j.rawShared, j.Recipients[i].raw)
		h, err := all.decode()
		if err != nil {
			return nil, nil, err
		}
		if err := checkCritical(j.rawProtected, all, opts.Critical, jweRegistered); err != nil {
			lastErr = err
			continue
		}
		if !contains(opts.KeyAlgorithms, h.Algorithm) {
			lastErr = fmt.Errorf("jose: key management algorithm %q not accepted", h.Algorithm)
			continue
		}
		if len(opts.ContentEncryption) > 0 && !contains(opts.ContentEncryption, h.Encryption) {
			lastErr = fmt.Errorf("jose: content encryption %q not accepted", h.Encryption)
			continue
		}
		ca, ok := lookupContentAlg(h.Encryption)
		if !ok {
			lastErr = fmt.Errorf("jose: unsupported content encryption %q", h.Encryption)
			continue
		}
		if h.Compression != "" && h.Compression != "DEF" {
			lastErr = fmt.Errorf("jose: unsupported compression %q", h.Compression)
			continue
		}
		keys, err := candidateKeys(ctx, key, h, func(k any) bool { return encKeyFits(h.Algorithm, k) })
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, fmt.Errorf("jose: decrypt: %w", ctxErr)
			}
			lastErr = err
			continue
		}
		if err := checkCandidateCount(len(keys), opts.MaxCandidateKeys, h, "a recipient", "DecryptOptions"); err != nil {
			lastErr = err
			continue
		}
		for _, k := range keys {
			if err := ctx.Err(); err != nil {
				return nil, nil, fmt.Errorf("jose: decrypt: %w", err)
			}
			cek, err := j.unwrapCEK(h, ca, k, j.Recipients[i].encryptedKey, budget)
			if err != nil {
				lastErr = err
				continue
			}
			pt, err := ca.open(cek, j.iv, j.ct, j.tag, j.fullAAD())
			if err != nil {
				lastErr = err
				continue
			}
			if h.Compression == "DEF" {
				limit := opts.MaxDecompressed
				switch {
				case limit == 0:
					limit = DefaultMaxDecompressed
				case limit < 0 || limit == math.MaxInt64:
					limit = math.MaxInt64 - 1 // no limit; one byte more is read
				}
				r := flate.NewReader(bytes.NewReader(pt))
				out, err := io.ReadAll(io.LimitReader(r, limit+1))
				if err != nil {
					return nil, nil, fmt.Errorf("jose: decompressing: %w", err)
				}
				if int64(len(out)) > limit {
					return nil, nil, fmt.Errorf("%w: decompressed plaintext over %d bytes", ErrTooLarge, limit)
				}
				pt = out
			}
			return pt, h, nil
		}
	}
	if budget.spent {
		return nil, nil, fmt.Errorf("%w: PBES2 iterations over the limit of %d for one Decrypt", ErrTooLarge, budget.total)
	}
	return nil, nil, lastErr
}

// pbes2Budget counts the PBES2 iterations left for one Decrypt.
type pbes2Budget struct {
	per   int  // largest p2c for one derivation
	total int  // limit for the whole Decrypt; math.MaxInt means none
	left  int  // iterations not yet spent
	spent bool // a derivation was refused because the total ran out
}

func newPBES2Budget(opts *DecryptOptions) *pbes2Budget {
	per := opts.MaxPBES2Count
	switch {
	case per == 0:
		per = DefaultMaxPBES2Count
	case per < 0:
		per = math.MaxInt // no cap
	}
	total := opts.MaxPBES2Total
	switch {
	case total < 0, total == 0 && per > math.MaxInt/2:
		total = math.MaxInt // no limit
	case total == 0:
		total = 2 * per
	}
	return &pbes2Budget{per: per, total: total, left: total}
}

// charge takes n iterations from the budget, or reports that they do not
// fit.
func (b *pbes2Budget) charge(n int) bool {
	if b.total == math.MaxInt {
		return true
	}
	if n > b.left {
		b.spent = true
		return false
	}
	b.left -= n
	return true
}

func (j *JWE) unwrapCEK(h *Header, ca contentAlg, key any, ek []byte, budget *pbes2Budget) ([]byte, error) {
	ka, _ := lookupKeyAlg(h.Algorithm)
	op := "unwrapKey"
	if ka.kind == "ecdh" || ka.kind == "dir" {
		op = "deriveKey"
	}
	if _, err := unwrapKey(key, h.Algorithm, "enc", op); err != nil && ka.kind != "dir" {
		return nil, err
	}
	if ka.direct() && len(ek) != 0 {
		return nil, errors.New("jose: direct key agreement with a non-empty encrypted key")
	}
	switch ka.kind {
	case "dir":
		k, _ := symKey(key)
		if len(k) != ca.keyLen {
			return nil, errors.New("jose: dir key has the wrong length")
		}
		return k, nil
	case "rsa15", "oaep":
		priv := goKey(key)
		dec, ok := priv.(crypto.Decrypter)
		if !ok {
			return nil, errors.New("jose: RSA key management needs a private key")
		}
		pub, ok := dec.Public().(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("jose: RSA key management needs an RSA key")
		}
		if err := checkRSASize(pub); err != nil {
			return nil, err
		}
		if ka.kind == "oaep" {
			cek, err := dec.Decrypt(rand.Reader, ek, &rsa.OAEPOptions{Hash: ka.hash})
			if err != nil {
				return nil, ErrVerification
			}
			return cek, nil
		}
		// RSA1_5: on any padding error continue with a random CEK, so the
		// failure shows only as a content authentication failure
		// (RFC 7516 section 11.5).
		cek := make([]byte, ca.keyLen)
		if _, err := io.ReadFull(rand.Reader, cek); err != nil {
			return nil, err
		}
		rp, ok := priv.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("jose: RSA1_5 needs an *rsa.PrivateKey")
		}
		if err := rsa.DecryptPKCS1v15SessionKey(nil, rp, ek, cek); err != nil {
			return nil, ErrVerification
		}
		return cek, nil
	case "kw":
		kek, _ := symKey(key)
		return aesKeyUnwrap(kek, ek)
	case "gcmkw":
		kek, _ := symKey(key)
		if len(h.IV) != 12 || len(h.Tag) != 16 {
			return nil, errors.New("jose: AES GCM key wrap needs a 96-bit iv and 128-bit tag")
		}
		return contentAlg{len(kek), false, 0}.open(kek, h.IV, ek, h.Tag, nil)
	case "pbes2":
		pw, _ := symKey(key)
		if h.P2C > budget.per {
			return nil, fmt.Errorf("%w: PBES2 count %d over %d", ErrTooLarge, h.P2C, budget.per)
		}
		if h.P2C < 1 {
			return nil, fmt.Errorf("jose: PBES2 count %d outside 1..%d", h.P2C, budget.per)
		}
		if len(h.P2S) < 8 {
			return nil, errors.New("jose: PBES2 salt must be at least 8 bytes")
		}
		if !budget.charge(h.P2C) {
			return nil, fmt.Errorf("%w: PBES2 iterations over the limit of %d for one Decrypt", ErrTooLarge, budget.total)
		}
		kek, err := pbes2Derive(h.Algorithm, ka, pw, h.P2S, h.P2C)
		if err != nil {
			return nil, err
		}
		return aesKeyUnwrap(kek, ek)
	case "ecdh":
		priv, err := toECDHPrivate(key)
		if err != nil {
			return nil, err
		}
		if h.EPK == nil {
			return nil, errors.New(`jose: ECDH-ES without "epk"`)
		}
		pub, err := toECDHPublic(h.EPK)
		if err != nil {
			return nil, err
		}
		if pub.Curve() != priv.Curve() {
			return nil, errors.New("jose: epk curve does not match the key")
		}
		z, err := priv.ECDH(pub)
		if err != nil {
			return nil, err
		}
		if ka.kwBytes == 0 {
			return concatKDF(z, h.Encryption, h.APU, h.APV, ca.keyLen), nil
		}
		return aesKeyUnwrap(concatKDF(z, h.Algorithm, h.APU, h.APV, ka.kwBytes), ek)
	}
	return nil, fmt.Errorf("jose: unsupported key management algorithm %q", h.Algorithm)
}

// DecryptCompact parses a compact JWE and decrypts it in one step. It is
// DecryptCompactContext with context.Background().
func DecryptCompact(token string, key any, opts *DecryptOptions) ([]byte, *Header, error) {
	return DecryptCompactContext(context.Background(), token, key, opts)
}

// DecryptCompactContext is DecryptCompact with a context, passed to
// DecryptContext.
func DecryptCompactContext(ctx context.Context, token string, key any, opts *DecryptOptions) ([]byte, *Header, error) {
	j, err := ParseJWE([]byte(token))
	if err != nil {
		return nil, nil, err
	}
	return j.DecryptContext(ctx, key, opts)
}
