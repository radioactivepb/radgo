// Package pkcs12 reads PKCS#12 (.p12 / .pfx) files: the private key, its
// certificate and any CA certificates. Decode returns the key and its
// certificate, as golang.org/x/crypto/pkcs12 does, and fails with an error
// wrapping ErrExtraCertificates when the file holds other certificates
// too; DecodeChain also returns the CA certificates:
//
//	key, cert, caCerts, err := pkcs12.DecodeChain(pfxData, password)
//
// It understands the modern OpenSSL 3 layout (PBES2 with PBKDF2 and AES,
// HMAC-SHA256 MAC) and the legacy one (pbeWithSHAAnd3-KeyTripleDES-CBC,
// pbeWithSHAAnd40BitRC2-CBC, SHA-1 MAC).
//
// A file must carry a MAC (password integrity); files without one are
// rejected with ErrNoMAC unless DecodeOptions.AllowNoMAC is set. Key
// derivation work is bounded per derivation and for the whole file, and
// the number of bags is bounded (see DecodeOptions).
//
// PBMAC1 integrity (RFC 9579, written by OpenSSL 3.4 and later with
// -pbmac1_pbkdf2) is not supported: such files are rejected with an error
// wrapping ErrUnsupported, as are other unknown MAC algorithms.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package pkcs12

import (
	"bytes"
	"crypto"
	"crypto/cipher"
	"crypto/des"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"hash"
	"math"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/v2/crypto/pkcs8"
	"git.radon.win/radon/radlib-go/v2/internal/errs"
)

// ErrIncorrectPassword is returned when the MAC does not verify or a bag
// does not decrypt.
var ErrIncorrectPassword = errors.New("pkcs12: wrong password")

// ErrNoMAC is returned when a file has no MAC (no MacData), so nothing
// protects its contents from tampering. DecodeChainWith with
// DecodeOptions.AllowNoMAC accepts such files.
var ErrNoMAC = errors.New("pkcs12: no MAC in data")

// ErrExtraCertificates is wrapped by the error Decode returns when the
// file holds certificates other than the private key's own (usually the
// CA chain). Decode never drops them silently; use DecodeChain to get
// them.
var ErrExtraCertificates = errors.New("pkcs12: file holds more certificates than the key's own; use DecodeChain")

// extraCertsError is the error Decode returns for a file with n
// certificates besides the key's own. It wraps ErrExtraCertificates.
type extraCertsError struct{ n int }

func (e *extraCertsError) Error() string {
	if e.n == 1 {
		return "pkcs12: file holds 1 more certificate; use DecodeChain"
	}
	return fmt.Sprintf("pkcs12: file holds %d more certificates; use DecodeChain", e.n)
}

func (e *extraCertsError) Unwrap() error { return ErrExtraCertificates }

// ErrTooLarge is wrapped by the error returned when a file goes over one of
// the limits in DecodeOptions: iterations per key derivation, iterations
// in total, or the number of bags.
var ErrTooLarge = errors.New("pkcs12: too large")

// ErrUnsupported is wrapped by the error returned when a file's MAC
// algorithm is not supported, PBMAC1 (RFC 9579) among them. Such a file
// is rejected even with DecodeOptions.AllowNoMAC: a MAC that cannot be
// checked is not treated as a missing one.
var ErrUnsupported = errs.Unsupported("pkcs12: unsupported")

// Default limits, used when the matching DecodeOptions field is zero.
const (
	// DefaultMaxIterations is the most iterations one key derivation
	// (the MAC key, or one encrypted bag or content) may ask for. With
	// the default total below, one derivation can in effect use at most
	// DefaultMaxTotalIterations; raise MaxTotalIterations to reach this.
	DefaultMaxIterations = 10_000_000
	// DefaultMaxTotalIterations is the most iterations all the key
	// derivations of one file may ask for together. Real files use about
	// 2,000 per derivation (OpenSSL's default is 2048) and a few
	// derivations, so this leaves a wide margin.
	DefaultMaxTotalIterations = 2_000_000
	// DefaultMaxBags is the most safe bags (keys, certificates and any
	// others) one file may hold.
	DefaultMaxBags = 1024
)

// DecodeOptions changes how DecodeChainWith reads a file. The zero value
// (and a nil *DecodeOptions) is what Decode and DecodeChain use: a MAC is required and
// the Default limits apply. A zero limit means its default and a negative
// one means no limit.
//
// No iteration limit (a negative MaxIterations or MaxTotalIterations) is
// for trusted files only. A file names its own iteration counts, up to
// math.MaxInt, and DecodeChainWith takes no context and cannot be
// cancelled, so a hostile file can then make it run key derivations for
// hours or longer: a denial of service on the CPU. The MAC key is derived
// before the password is checked, so this needs no password. PBES2 (AES)
// bags stay capped at 10,000,000 iterations each by crypto/pkcs8; the MAC
// and the legacy (3DES, RC2) schemes are not. No MaxBags limit is less
// costly, since the bags are in the file, but a hostile file can then
// make DecodeChainWith decrypt and parse as many bags as it holds.
//
// Key-derivation work is counted in iterations: each derivation is charged
// its iteration count, and the legacy PKCS#12 encryption schemes (3DES,
// RC2) run two derivations, a key and an IV. With an empty password the
// MAC may be checked twice (OpenSSL writes the empty password two ways),
// and the second check is charged too. PBES2 (AES) bags are also limited
// to 10,000,000 iterations by crypto/pkcs8, whatever MaxIterations says.
//
// The unit is approximate: an iteration costs one hash in the PKCS#12 KDF
// but one HMAC (two hashes) in PBKDF2, and a key longer than the hash
// (AES-256 with HMAC-SHA1, or a 3DES key with SHA-1) repeats the work per
// block without being charged again, so the real cost varies by up to
// about 4x between files that are charged the same. As a guide, 2,000,000
// PBKDF2-HMAC-SHA1 iterations for an AES-256 key take about 1.2 s on a
// current x86-64 core and a 2,000,000-iteration SHA-512 MAC about 0.6 s,
// so with the defaults a hostile file costs at most roughly 1-1.5 s of
// CPU when the password is known (only the MAC derivation runs before a
// wrong password is detected). Lower the limits for untrusted input that
// must be decoded faster.
type DecodeOptions struct {
	// AllowNoMAC accepts a file with no MAC. Its contents are then not
	// integrity-checked: anyone can change unencrypted bags (such as the
	// certificates) without knowing the password. If the key bag is not
	// encrypted either, the password is never checked and any password
	// works. A legacy (3DES/RC2) file with no MAC and an empty password
	// may read as ErrIncorrectPassword: without a MAC there is no way to
	// tell which of OpenSSL's two empty-password encodings was used, and
	// only the one with a terminator is tried. False rejects such a file
	// with ErrNoMAC.
	AllowNoMAC bool
	// MaxIterations is the most iterations one key derivation may ask
	// for. Zero means DefaultMaxIterations. A negative value means no
	// limit: for trusted files only, as a hostile file can then use
	// the CPU without end (see above).
	MaxIterations int
	// MaxTotalIterations is the most iterations all key derivations of
	// the file may ask for together. Zero means DefaultMaxTotalIterations.
	// A negative value means no limit: for trusted files only, as a
	// hostile file can then use the CPU without end (see above).
	MaxTotalIterations int
	// MaxBags is the most safe bags the file may hold. Zero means
	// DefaultMaxBags; a negative value means no limit.
	MaxBags int
}

var (
	oidData          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidEncryptedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 6}

	oidKeyBag         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 1}
	oidShroudedKeyBag = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 2}
	oidCertBag        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 3}
	oidX509Cert       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 22, 1}
	oidLocalKeyID     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 21}

	oidPBEWithSHA3DES   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 3}
	oidPBEWithSHA2DES   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 4}
	oidPBEWithSHARC2128 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 5}
	oidPBEWithSHARC240  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 6}
	oidPBES2            = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}

	oidPBMAC1 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 14}

	oidSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA224 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 4}
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
)

type algID struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type pfx struct {
	Version  int
	AuthSafe contentInfo
	MacData  macData `asn1:"optional"`
}

type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"tag:0,explicit,optional"`
}

type macData struct {
	Mac        digestInfo
	MacSalt    []byte
	Iterations int `asn1:"optional,default:1"`
}

type digestInfo struct {
	Algorithm algID
	Digest    []byte
}

type encryptedData struct {
	Version int
	Info    encryptedContentInfo
}

type encryptedContentInfo struct {
	ContentType asn1.ObjectIdentifier
	Algorithm   algID
	Content     []byte `asn1:"tag:0,optional"`
}

type safeBag struct {
	ID         asn1.ObjectIdentifier
	Value      asn1.RawValue     `asn1:"tag:0,explicit"`
	Attributes []pkcs12Attribute `asn1:"set,optional"`
}

type pkcs12Attribute struct {
	ID    asn1.ObjectIdentifier
	Value asn1.RawValue `asn1:"set"`
}

type certBag struct {
	ID   asn1.ObjectIdentifier
	Data []byte `asn1:"tag:0,explicit"`
}

type pbeParams struct {
	Salt       []byte
	Iterations int
}

type encryptedPrivateKeyInfo struct {
	Algorithm algID
	Data      []byte
}

// Decode reads a PKCS#12 file and returns its private key and the
// certificate that belongs to it, like golang.org/x/crypto/pkcs12.Decode.
// A file that holds any other certificates (usually the CA chain) is
// rejected with an error wrapping ErrExtraCertificates, as x/crypto
// rejects it, so a chain is never dropped silently; use DecodeChain for
// such files.
//
// Decode is DecodeChainWith(pfxData, password, nil) for a file with no
// CA certificates: a file must carry a MAC (a file without one is
// rejected with an error wrapping ErrNoMAC) and the default limits apply
// (DefaultMaxIterations per key derivation, DefaultMaxTotalIterations for
// the whole file, DefaultMaxBags bags); going over a limit returns an
// error wrapping ErrTooLarge. A wrong password returns
// ErrIncorrectPassword. Decode is safe for concurrent use.
func Decode(pfxData []byte, password string) (privateKey any, certificate *x509.Certificate, err error) {
	k, c, caCerts, err := DecodeChainWith(pfxData, password, nil)
	if err != nil {
		return nil, nil, err
	}
	if len(caCerts) > 0 {
		return nil, nil, &extraCertsError{len(caCerts)}
	}
	return k, c, nil
}

// DecodeChain reads a PKCS#12 file. It returns the private key, the
// certificate that belongs to it and the remaining certificates (usually
// the CA chain), like software.sslmate.com/src/go-pkcs12.DecodeChain.
// It is DecodeChainWith(pfxData, password, nil), with the same MAC
// requirement, limits and errors as Decode, except that other
// certificates are returned in caCerts instead of being an error. It is
// safe for concurrent use.
func DecodeChain(pfxData []byte, password string) (privateKey any, certificate *x509.Certificate, caCerts []*x509.Certificate, err error) {
	return DecodeChainWith(pfxData, password, nil)
}

// DecodeChainWith is DecodeChain with options. A nil opt means the
// defaults, the same as Decode and DecodeChain. It is safe for concurrent
// use.
func DecodeChainWith(pfxData []byte, password string, opt *DecodeOptions) (privateKey any, certificate *x509.Certificate, caCerts []*x509.Certificate, err error) {
	k, c, chain, err := decode(pfxData, password, opt)
	if err != nil {
		return nil, nil, nil, err
	}
	return k, c, chain, nil
}

// decodeLimits returns opt with its limits resolved.
func decodeLimits(opt *DecodeOptions) DecodeOptions {
	var o DecodeOptions
	if opt != nil {
		o = *opt
	}
	o.MaxIterations = limit(o.MaxIterations, DefaultMaxIterations)
	o.MaxTotalIterations = limit(o.MaxTotalIterations, DefaultMaxTotalIterations)
	o.MaxBags = limit(o.MaxBags, DefaultMaxBags)
	return o
}

// limit resolves a limit: zero is def and a negative value is no limit,
// math.MaxInt.
func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}

// budget counts PKCS#12 and PBKDF2 key-derivation iterations.
type budget struct {
	perKDF int // most iterations one derivation may ask for
	total  int // most iterations for the whole file; math.MaxInt is no limit
	left   int // iterations left for the whole file
}

// charge takes n derivations of iter iterations each from the budget.
func (b *budget) charge(iter, n int) error {
	if iter <= 0 {
		return errors.New("pkcs12: bad iteration count")
	}
	if iter > b.perKDF {
		return fmt.Errorf("%w: iteration count %d over the limit of %d", ErrTooLarge, iter, b.perKDF)
	}
	if b.total == math.MaxInt {
		return nil // no total limit
	}
	for ; n > 0; n-- {
		if iter > b.left {
			return fmt.Errorf("%w: key derivations need more than %d iterations in total", ErrTooLarge, b.total)
		}
		b.left -= iter
	}
	return nil
}

// pbeCost returns the iteration count of a bag or content encryption
// algorithm and how many derivations it runs: the legacy PKCS#12 schemes
// derive a key and an IV (two), PBES2 derives one key. A PBES2 header that
// does not parse costs nothing here; pkcs8 rejects it later.
func pbeCost(alg algID) (iter, n int, err error) {
	if alg.Algorithm.Equal(oidPBES2) {
		var p struct {
			KDF algID
			Enc algID
		}
		if _, err := asn1.Unmarshal(alg.Parameters.FullBytes, &p); err != nil {
			return 0, 0, nil
		}
		var kp struct {
			Salt []byte
			Iter int
			Rest asn1.RawValue `asn1:"optional"`
			More asn1.RawValue `asn1:"optional"`
		}
		if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &kp); err != nil {
			return 0, 0, nil
		}
		return kp.Iter, 1, nil
	}
	var p pbeParams
	if _, err := asn1.Unmarshal(alg.Parameters.FullBytes, &p); err != nil {
		return 0, 0, fmt.Errorf("pkcs12: %w", err)
	}
	return p.Iterations, 2, nil
}

func decode(data []byte, password string, opt *DecodeOptions) (key crypto.PrivateKey, leaf *x509.Certificate, chain []*x509.Certificate, err error) {
	o := decodeLimits(opt)
	work := budget{perKDF: o.MaxIterations, total: o.MaxTotalIterations, left: o.MaxTotalIterations}

	var p pfx
	rest, err := asn1.Unmarshal(data, &p)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	if len(rest) != 0 {
		return nil, nil, nil, errors.New("pkcs12: trailing data")
	}
	if p.Version != 3 {
		return nil, nil, nil, fmt.Errorf("pkcs12: unsupported version %d", p.Version)
	}
	if !p.AuthSafe.ContentType.Equal(oidData) {
		return nil, nil, nil, errors.New("pkcs12: only password integrity mode is supported")
	}
	var authSafe []byte
	if _, err := asn1.Unmarshal(p.AuthSafe.Content.Bytes, &authSafe); err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	hasMAC := len(p.MacData.Mac.Algorithm.Algorithm) > 0
	if !hasMAC && !o.AllowNoMAC {
		return nil, nil, nil, ErrNoMAC
	}

	var infos []contentInfo
	if _, err := asn1.Unmarshal(authSafe, &infos); err != nil {
		return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
	}
	// Charge every derivation known before any is run, so a file whose
	// MAC and encrypted contents together are over budget fails at once.
	if hasMAC {
		if p.MacData.Iterations <= 0 {
			return nil, nil, nil, errors.New("pkcs12: bad MAC iteration count")
		}
		if err := work.charge(p.MacData.Iterations, 1); err != nil {
			return nil, nil, nil, err
		}
	}
	eds := make([]*encryptedData, len(infos))
	for i, ci := range infos {
		if !ci.ContentType.Equal(oidEncryptedData) {
			continue
		}
		var ed encryptedData
		if _, err := asn1.Unmarshal(ci.Content.Bytes, &ed); err != nil {
			return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
		}
		iter, n, err := pbeCost(ed.Info.Algorithm)
		if err != nil {
			return nil, nil, nil, err
		}
		if n > 0 {
			if err := work.charge(iter, n); err != nil {
				return nil, nil, nil, err
			}
		}
		eds[i] = &ed
	}

	// The BMPString password: OpenSSL treats an empty password as either
	// zero bytes or a lone terminator depending on version, so try both.
	bmp := bmpPassword(password)
	if hasMAC {
		ok, err := verifyMAC(&p.MacData, authSafe, bmp)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok && password == "" {
			if err := work.charge(p.MacData.Iterations, 1); err != nil {
				return nil, nil, nil, err
			}
			bmp = nil
			ok, _ = verifyMAC(&p.MacData, authSafe, bmp)
		}
		if !ok {
			return nil, nil, nil, ErrIncorrectPassword
		}
	}

	type keyEntry struct {
		key crypto.PrivateKey
		id  []byte
	}
	type certEntry struct {
		cert *x509.Certificate
		id   []byte
	}
	var keys []keyEntry
	var certs []certEntry
	nbags := 0
	for i, ci := range infos {
		var contents []byte
		switch {
		case ci.ContentType.Equal(oidData):
			if _, err := asn1.Unmarshal(ci.Content.Bytes, &contents); err != nil {
				return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
			}
		case ci.ContentType.Equal(oidEncryptedData):
			ed := eds[i]
			if contents, err = decrypt(ed.Info.Algorithm, ed.Info.Content, password, bmp); err != nil {
				return nil, nil, nil, err
			}
		default:
			return nil, nil, nil, fmt.Errorf("pkcs12: unsupported content type %v", ci.ContentType)
		}
		var bags []safeBag
		if _, err := asn1.Unmarshal(contents, &bags); err != nil {
			return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
		}
		if nbags += len(bags); nbags > o.MaxBags {
			return nil, nil, nil, fmt.Errorf("%w: more than %d bags", ErrTooLarge, o.MaxBags)
		}
		for _, b := range bags {
			id := localKeyID(b.Attributes)
			switch {
			case b.ID.Equal(oidCertBag):
				var cb certBag
				if _, err := asn1.Unmarshal(b.Value.Bytes, &cb); err != nil {
					return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
				}
				if !cb.ID.Equal(oidX509Cert) {
					continue
				}
				c, err := x509.ParseCertificate(cb.Data)
				if err != nil {
					return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
				}
				certs = append(certs, certEntry{c, id})
			case b.ID.Equal(oidKeyBag), b.ID.Equal(oidShroudedKeyBag):
				der := b.Value.Bytes
				if b.ID.Equal(oidShroudedKeyBag) {
					var epki encryptedPrivateKeyInfo
					if _, err := asn1.Unmarshal(der, &epki); err != nil {
						return nil, nil, nil, fmt.Errorf("pkcs12: %w", err)
					}
					// Only a budget refusal is reported as itself; every
					// other failure here reads as a wrong password.
					iter, n, err := pbeCost(epki.Algorithm)
					if err != nil {
						return nil, nil, nil, ErrIncorrectPassword
					}
					if n > 0 {
						if err := work.charge(iter, n); errors.Is(err, ErrTooLarge) {
							return nil, nil, nil, err
						} else if err != nil {
							return nil, nil, nil, ErrIncorrectPassword
						}
					}
					if epki.Algorithm.Algorithm.Equal(oidPBES2) {
						der, err = pkcs8.DecryptPKCS8(der, []byte(password))
					} else {
						der, err = decrypt(epki.Algorithm, epki.Data, password, bmp)
					}
					if err != nil {
						return nil, nil, nil, ErrIncorrectPassword
					}
				}
				k, err := parseKey(der)
				if err != nil {
					return nil, nil, nil, err
				}
				keys = append(keys, keyEntry{k, id})
			}
		}
	}
	if len(keys) == 0 {
		return nil, nil, nil, errors.New("pkcs12: no private key found")
	}
	key = keys[0].key
	leafIdx := -1
	for i, c := range certs {
		if keys[0].id != nil && bytes.Equal(c.id, keys[0].id) {
			leafIdx = i
			break
		}
	}
	if leafIdx < 0 {
		for i, c := range certs {
			if samePublicKey(key, c.cert.PublicKey) {
				leafIdx = i
				break
			}
		}
	}
	if leafIdx < 0 {
		return nil, nil, nil, errors.New("pkcs12: no certificate matches the private key")
	}
	leaf = certs[leafIdx].cert
	for i, c := range certs {
		if i != leafIdx {
			chain = append(chain, c.cert)
		}
	}
	return key, leaf, chain, nil
}

func parseKey(der []byte) (crypto.PrivateKey, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k, nil
	}
	return nil, ErrIncorrectPassword
}

func samePublicKey(priv crypto.PrivateKey, pub crypto.PublicKey) bool {
	type equaler interface{ Equal(crypto.PublicKey) bool }
	var kp crypto.PublicKey
	switch k := priv.(type) {
	case *rsa.PrivateKey:
		kp = &k.PublicKey
	case *ecdsa.PrivateKey:
		kp = &k.PublicKey
	case ed25519.PrivateKey:
		kp = k.Public()
	default:
		return false
	}
	e, ok := kp.(equaler)
	return ok && e.Equal(pub)
}

func localKeyID(attrs []pkcs12Attribute) []byte {
	for _, a := range attrs {
		if a.ID.Equal(oidLocalKeyID) {
			var id []byte
			if _, err := asn1.Unmarshal(a.Value.Bytes, &id); err == nil {
				return id
			}
		}
	}
	return nil
}

func bmpPassword(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, 2*len(u)+2)
	for _, c := range u {
		out = append(out, byte(c>>8), byte(c))
	}
	return append(out, 0, 0)
}

func hashFor(oid asn1.ObjectIdentifier) (func() hash.Hash, int, error) {
	switch {
	case oid.Equal(oidSHA1):
		return sha1.New, 64, nil
	case oid.Equal(oidSHA224):
		return sha256.New224, 64, nil
	case oid.Equal(oidSHA256):
		return sha256.New, 64, nil
	case oid.Equal(oidSHA384):
		return sha512.New384, 128, nil
	case oid.Equal(oidSHA512):
		return sha512.New, 128, nil
	}
	if oid.Equal(oidPBMAC1) {
		return nil, 0, fmt.Errorf("%w: MAC algorithm PBMAC1 (%v)", ErrUnsupported, oid)
	}
	return nil, 0, fmt.Errorf("%w: MAC algorithm %v", ErrUnsupported, oid)
}

func verifyMAC(md *macData, content, bmp []byte) (bool, error) {
	h, v, err := hashFor(md.Mac.Algorithm.Algorithm)
	if err != nil {
		return false, err
	}
	if md.Iterations <= 0 {
		return false, errors.New("pkcs12: bad MAC iteration count")
	}
	key := kdf(h, v, h().Size(), 3, md.MacSalt, bmp, md.Iterations)
	m := hmac.New(h, key)
	m.Write(content)
	return hmac.Equal(m.Sum(nil), md.Mac.Digest), nil
}

// kdf is the PKCS#12 key derivation function (RFC 7292 appendix B.2).
func kdf(h func() hash.Hash, v, size int, id byte, salt, pass []byte, iter int) []byte {
	D := bytes.Repeat([]byte{id}, v)
	fill := func(b []byte) []byte {
		if len(b) == 0 {
			return nil
		}
		n := v * ((len(b) + v - 1) / v)
		out := make([]byte, n)
		for i := range out {
			out[i] = b[i%len(b)]
		}
		return out
	}
	I := append(fill(salt), fill(pass)...)
	var out []byte
	for len(out) < size {
		hh := h()
		hh.Write(D)
		hh.Write(I)
		A := hh.Sum(nil)
		for i := 1; i < iter; i++ {
			hh.Reset()
			hh.Write(A)
			A = hh.Sum(A[:0])
		}
		out = append(out, A...)
		if len(out) >= size {
			break
		}
		B := make([]byte, v)
		for i := range B {
			B[i] = A[i%len(A)]
		}
		for j := 0; j < len(I); j += v {
			// I_j = (I_j + B + 1) mod 2^(8v)
			carry := 1
			for k := v - 1; k >= 0; k-- {
				s := int(I[j+k]) + int(B[k]) + carry
				I[j+k] = byte(s)
				carry = s >> 8
			}
		}
	}
	return out[:size]
}

func decrypt(alg algID, data []byte, password string, bmp []byte) ([]byte, error) {
	if alg.Algorithm.Equal(oidPBES2) {
		// PBES2 inside PKCS#12 uses the password as plain UTF-8 bytes.
		der, err := asn1.Marshal(encryptedPrivateKeyInfo{Algorithm: alg, Data: data})
		if err != nil {
			return nil, err
		}
		out, err := pkcs8.DecryptPKCS8(der, []byte(password))
		if err != nil {
			return nil, ErrIncorrectPassword
		}
		return out, nil
	}
	var p pbeParams
	if _, err := asn1.Unmarshal(alg.Parameters.FullBytes, &p); err != nil {
		return nil, fmt.Errorf("pkcs12: %w", err)
	}
	if p.Iterations <= 0 {
		return nil, errors.New("pkcs12: bad iteration count")
	}
	var block cipher.Block
	switch {
	case alg.Algorithm.Equal(oidPBEWithSHA3DES), alg.Algorithm.Equal(oidPBEWithSHA2DES):
		key := kdf(sha1.New, 64, 24, 1, p.Salt, bmp, p.Iterations)
		if alg.Algorithm.Equal(oidPBEWithSHA2DES) {
			key = append(key[:16:16], key[:8]...)
		}
		block, _ = des.NewTripleDESCipher(key)
	case alg.Algorithm.Equal(oidPBEWithSHARC240):
		block = newRC2(kdf(sha1.New, 64, 5, 1, p.Salt, bmp, p.Iterations), 40)
	case alg.Algorithm.Equal(oidPBEWithSHARC2128):
		block = newRC2(kdf(sha1.New, 64, 16, 1, p.Salt, bmp, p.Iterations), 128)
	default:
		return nil, fmt.Errorf("pkcs12: unsupported encryption %v", alg.Algorithm)
	}
	iv := kdf(sha1.New, 64, 8, 2, p.Salt, bmp, p.Iterations)
	if len(data) == 0 || len(data)%8 != 0 {
		return nil, ErrIncorrectPassword
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > 8 {
		return nil, ErrIncorrectPassword
	}
	for _, c := range out[len(out)-pad:] {
		if int(c) != pad {
			return nil, ErrIncorrectPassword
		}
	}
	return out[:len(out)-pad], nil
}
