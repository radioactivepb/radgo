package webauthn

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"git.radon.win/radon/radlib-go/v2/crypto/cose"
	"git.radon.win/radon/radlib-go/v2/encoding/cbor"
)

// Attestation types (WebAuthn section 6.5.4).
const (
	AttestationNone   = "none"
	AttestationSelf   = "self"
	AttestationBasic  = "basic"
	AttestationAttCA  = "attca"
	AttestationAnonCA = "anonca"
)

type attestationObject struct {
	Fmt      string                     `cbor:"fmt"`
	AttStmt  map[string]cbor.RawMessage `cbor:"attStmt"`
	AuthData []byte                     `cbor:"authData"`
}

// attestationResult is what a format verifier reports.
type attestationResult struct {
	typ   string
	chain []*x509.Certificate // leaf first
}

var (
	oidFIDOAAGUID      = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 45724, 1, 1, 4}
	oidAppleNonce      = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 8, 2}
	oidAndroidKey      = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 1, 17}
	oidTCGKpAIKCert    = asn1.ObjectIdentifier{2, 23, 133, 8, 3}
	oidSubjectAltName  = asn1.ObjectIdentifier{2, 5, 29, 17}
	oidOrganizationalU = asn1.ObjectIdentifier{2, 5, 4, 11}
)

func stmtInt(st map[string]cbor.RawMessage, name string) (int, error) {
	raw, ok := st[name]
	if !ok {
		return 0, fmt.Errorf("webauthn: attStmt has no %q", name)
	}
	var v int
	if err := cbor.Unmarshal(raw, &v); err != nil {
		return 0, fmt.Errorf("webauthn: attStmt %q is not an integer", name)
	}
	return v, nil
}

func stmtBytes(st map[string]cbor.RawMessage, name string) ([]byte, error) {
	raw, ok := st[name]
	if !ok {
		return nil, fmt.Errorf("webauthn: attStmt has no %q", name)
	}
	var v []byte
	if err := cbor.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("webauthn: attStmt %q is not a byte string", name)
	}
	return v, nil
}

func stmtChain(st map[string]cbor.RawMessage) ([]*x509.Certificate, error) {
	raw, ok := st["x5c"]
	if !ok {
		return nil, nil
	}
	var ders [][]byte
	if err := cbor.Unmarshal(raw, &ders); err != nil || len(ders) == 0 {
		return nil, errors.New("webauthn: attStmt x5c is not a non-empty array of byte strings")
	}
	var out []*x509.Certificate
	for _, d := range ders {
		c, err := x509.ParseCertificate(d)
		if err != nil {
			return nil, fmt.Errorf("webauthn: attestation certificate: %v", err)
		}
		out = append(out, c)
	}
	return out, nil
}

// checkAAGUIDExt checks the id-fido-gen-ce-aaguid extension if present.
func checkAAGUIDExt(cert *x509.Certificate, aaguid []byte) error {
	for _, e := range cert.Extensions {
		if e.Id.Equal(oidFIDOAAGUID) {
			if e.Critical {
				return errors.New("webauthn: aaguid extension must not be critical")
			}
			var v []byte
			if _, err := asn1.Unmarshal(e.Value, &v); err != nil || !bytes.Equal(v, aaguid) {
				return errors.New("webauthn: certificate aaguid does not match authenticator data")
			}
		}
	}
	return nil
}

func samePublicKey(a crypto.PublicKey, b crypto.PublicKey) bool {
	k, ok := a.(interface{ Equal(crypto.PublicKey) bool })
	return ok && k.Equal(b)
}

// verifyAttestation dispatches on the attestation statement format.
func verifyAttestation(obj *attestationObject, ad *AuthenticatorData, cdh []byte) (*attestationResult, error) {
	st := obj.AttStmt
	signed := append(append([]byte(nil), obj.AuthData...), cdh...)
	switch obj.Fmt {
	case "none":
		if len(st) != 0 {
			return nil, errors.New(`webauthn: "none" attestation with a non-empty statement`)
		}
		return &attestationResult{typ: AttestationNone}, nil

	case "packed":
		alg, err := stmtInt(st, "alg")
		if err != nil {
			return nil, err
		}
		sig, err := stmtBytes(st, "sig")
		if err != nil {
			return nil, err
		}
		chain, err := stmtChain(st)
		if err != nil {
			return nil, err
		}
		if chain == nil {
			// Self attestation.
			if ad.Key.Algorithm != alg {
				return nil, errors.New("webauthn: self attestation alg does not match the credential key")
			}
			if err := ad.Key.Verify(alg, signed, sig, cose.ASN1); err != nil {
				return nil, fmt.Errorf("webauthn: packed self attestation: %w", err)
			}
			return &attestationResult{typ: AttestationSelf}, nil
		}
		leaf := chain[0]
		if err := cose.VerifyWith(leaf.PublicKey, alg, signed, sig, cose.ASN1); err != nil {
			return nil, fmt.Errorf("webauthn: packed attestation: %w", err)
		}
		if err := checkPackedCert(leaf); err != nil {
			return nil, err
		}
		if err := checkAAGUIDExt(leaf, ad.AAGUID); err != nil {
			return nil, err
		}
		return &attestationResult{typ: AttestationBasic, chain: chain}, nil

	case "fido-u2f":
		sig, err := stmtBytes(st, "sig")
		if err != nil {
			return nil, err
		}
		chain, err := stmtChain(st)
		if err != nil || len(chain) != 1 {
			return nil, errors.New("webauthn: fido-u2f needs exactly one attestation certificate")
		}
		cp, ok := chain[0].PublicKey.(*ecdsa.PublicKey)
		if !ok || cp.Curve != elliptic.P256() {
			return nil, errors.New("webauthn: fido-u2f certificate key must be P-256")
		}
		kp, ok := ad.Key.Public.(*ecdsa.PublicKey)
		if !ok || kp.Curve != elliptic.P256() {
			return nil, errors.New("webauthn: fido-u2f credential key must be P-256")
		}
		var v []byte
		v = append(v, 0)
		v = append(v, ad.RPIDHash[:]...)
		v = append(v, cdh...)
		v = append(v, ad.CredentialID...)
		v = append(v, 4)
		v = append(v, kp.X.FillBytes(make([]byte, 32))...)
		v = append(v, kp.Y.FillBytes(make([]byte, 32))...)
		if err := cose.VerifyWith(cp, cose.ES256, v, sig, cose.ASN1); err != nil {
			return nil, fmt.Errorf("webauthn: fido-u2f attestation: %w", err)
		}
		return &attestationResult{typ: AttestationBasic, chain: chain}, nil

	case "apple":
		chain, err := stmtChain(st)
		if err != nil || len(chain) == 0 {
			return nil, errors.New("webauthn: apple attestation needs x5c")
		}
		leaf := chain[0]
		nonce := sha256.Sum256(signed)
		var found bool
		for _, e := range leaf.Extensions {
			if !e.Id.Equal(oidAppleNonce) {
				continue
			}
			var outer asn1.RawValue
			if _, err := asn1.Unmarshal(e.Value, &outer); err != nil {
				return nil, errors.New("webauthn: apple nonce extension is malformed")
			}
			var tagged asn1.RawValue
			if _, err := asn1.Unmarshal(outer.Bytes, &tagged); err != nil || tagged.Tag != 1 {
				return nil, errors.New("webauthn: apple nonce extension is malformed")
			}
			var got []byte
			if _, err := asn1.Unmarshal(tagged.Bytes, &got); err != nil {
				return nil, errors.New("webauthn: apple nonce extension is malformed")
			}
			if subtle.ConstantTimeCompare(got, nonce[:]) != 1 {
				return nil, errors.New("webauthn: apple attestation nonce does not match")
			}
			found = true
		}
		if !found {
			return nil, errors.New("webauthn: apple attestation certificate has no nonce")
		}
		if !samePublicKey(ad.Key.Public, leaf.PublicKey) {
			return nil, errors.New("webauthn: apple certificate key does not match the credential")
		}
		return &attestationResult{typ: AttestationAnonCA, chain: chain}, nil

	case "android-key":
		alg, err := stmtInt(st, "alg")
		if err != nil {
			return nil, err
		}
		sig, err := stmtBytes(st, "sig")
		if err != nil {
			return nil, err
		}
		chain, err := stmtChain(st)
		if err != nil || len(chain) == 0 {
			return nil, errors.New("webauthn: android-key attestation needs x5c")
		}
		leaf := chain[0]
		if err := cose.VerifyWith(leaf.PublicKey, alg, signed, sig, cose.ASN1); err != nil {
			return nil, fmt.Errorf("webauthn: android-key attestation: %w", err)
		}
		if !samePublicKey(ad.Key.Public, leaf.PublicKey) {
			return nil, errors.New("webauthn: android-key certificate key does not match the credential")
		}
		if err := checkAndroidKeyDescription(leaf, cdh); err != nil {
			return nil, err
		}
		return &attestationResult{typ: AttestationBasic, chain: chain}, nil

	case "tpm":
		return verifyTPM(st, ad, signed)

	case "android-safetynet":
		return nil, fmt.Errorf("webauthn: %q attestation is deprecated and not supported", obj.Fmt)
	}
	return nil, fmt.Errorf("webauthn: unknown attestation format %q", obj.Fmt)
}

// checkPackedCert applies the packed attestation certificate requirements
// (WebAuthn section 8.2.1).
func checkPackedCert(c *x509.Certificate) error {
	if c.Version != 3 {
		return errors.New("webauthn: attestation certificate must be X.509 v3")
	}
	if len(c.Subject.Country) == 0 || len(c.Subject.Organization) == 0 || c.Subject.CommonName == "" {
		return errors.New("webauthn: attestation certificate subject lacks C, O or CN")
	}
	ou := false
	for _, n := range c.Subject.Names {
		if n.Type.Equal(oidOrganizationalU) && n.Value == "Authenticator Attestation" {
			ou = true
		}
	}
	if !ou {
		return errors.New(`webauthn: attestation certificate OU must be "Authenticator Attestation"`)
	}
	if c.BasicConstraintsValid && c.IsCA {
		return errors.New("webauthn: attestation certificate must not be a CA")
	}
	return nil
}

// checkAndroidKeyDescription checks the Android key attestation extension
// (WebAuthn section 8.4).
func checkAndroidKeyDescription(c *x509.Certificate, cdh []byte) error {
	var ext []byte
	for _, e := range c.Extensions {
		if e.Id.Equal(oidAndroidKey) {
			ext = e.Value
		}
	}
	if ext == nil {
		return errors.New("webauthn: android-key certificate has no key description")
	}
	var kd struct {
		AttestationVersion       int
		AttestationSecurityLevel asn1.Enumerated
		KeymasterVersion         int
		KeymasterSecurityLevel   asn1.Enumerated
		AttestationChallenge     []byte
		UniqueID                 []byte
		SoftwareEnforced         asn1.RawValue
		TeeEnforced              asn1.RawValue
	}
	if _, err := asn1.Unmarshal(ext, &kd); err != nil {
		return fmt.Errorf("webauthn: android key description: %v", err)
	}
	if subtle.ConstantTimeCompare(kd.AttestationChallenge, cdh) != 1 {
		return errors.New("webauthn: android key attestation challenge does not match")
	}
	sw, err := parseAuthList(kd.SoftwareEnforced.Bytes)
	if err != nil {
		return err
	}
	tee, err := parseAuthList(kd.TeeEnforced.Bytes)
	if err != nil {
		return err
	}
	if sw.allApplications || tee.allApplications {
		return errors.New("webauthn: android key is bound to all applications")
	}
	// The key must be generated in the device for signing; the TEE list is
	// preferred, the software list accepted (as most RPs do).
	auth := tee
	if !tee.hasOrigin {
		auth = sw
	}
	if !auth.hasOrigin || auth.origin != 0 {
		return errors.New("webauthn: android key was not generated on the device")
	}
	if !auth.purposeSign {
		return errors.New("webauthn: android key purpose does not include signing")
	}
	return nil
}

type authList struct {
	allApplications bool
	hasOrigin       bool
	origin          int
	purposeSign     bool
}

func parseAuthList(b []byte) (authList, error) {
	var l authList
	for len(b) > 0 {
		var f asn1.RawValue
		rest, err := asn1.Unmarshal(b, &f)
		if err != nil {
			return l, fmt.Errorf("webauthn: android authorization list: %v", err)
		}
		b = rest
		if f.Class != asn1.ClassContextSpecific {
			continue
		}
		switch f.Tag {
		case 1: // purpose: SET OF INTEGER
			var set asn1.RawValue
			if _, err := asn1.Unmarshal(f.Bytes, &set); err != nil {
				return l, err
			}
			inner := set.Bytes
			for len(inner) > 0 {
				var n int
				r, err := asn1.Unmarshal(inner, &n)
				if err != nil {
					return l, err
				}
				inner = r
				if n == 2 {
					l.purposeSign = true
				}
			}
		case 600:
			l.allApplications = true
		case 702:
			var n int
			if _, err := asn1.Unmarshal(f.Bytes, &n); err != nil {
				return l, err
			}
			l.hasOrigin, l.origin = true, n
		}
	}
	return l, nil
}

// TPM attestation (WebAuthn section 8.3).

const (
	tpmAlgRSA          = 0x0001
	tpmAlgSHA1         = 0x0004
	tpmAlgSHA256       = 0x000B
	tpmAlgSHA384       = 0x000C
	tpmAlgSHA512       = 0x000D
	tpmAlgECC          = 0x0023
	tpmGenerated       = 0xff544347
	tpmStAttestCertify = 0x8017
)

type tpmReader struct {
	b   []byte
	err error
}

func (r *tpmReader) u16() uint16 {
	if r.err != nil || len(r.b) < 2 {
		r.err = errors.New("webauthn: TPM structure truncated")
		return 0
	}
	v := binary.BigEndian.Uint16(r.b)
	r.b = r.b[2:]
	return v
}

func (r *tpmReader) u32() uint32 {
	if r.err != nil || len(r.b) < 4 {
		r.err = errors.New("webauthn: TPM structure truncated")
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *tpmReader) bytes(n int) []byte {
	if r.err != nil || len(r.b) < n {
		r.err = errors.New("webauthn: TPM structure truncated")
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *tpmReader) sized() []byte { return r.bytes(int(r.u16())) }

func tpmHash(alg uint16) (crypto.Hash, bool) {
	switch alg {
	case tpmAlgSHA1:
		return crypto.SHA1, true
	case tpmAlgSHA256:
		return crypto.SHA256, true
	case tpmAlgSHA384:
		return crypto.SHA384, true
	case tpmAlgSHA512:
		return crypto.SHA512, true
	}
	return 0, false
}

func coseHash(alg int) (crypto.Hash, bool) {
	switch alg {
	case cose.ES256, cose.RS256, cose.PS256:
		return crypto.SHA256, true
	case cose.ES384, cose.RS384, cose.PS384:
		return crypto.SHA384, true
	case cose.ES512, cose.RS512, cose.PS512:
		return crypto.SHA512, true
	case cose.RS1:
		return crypto.SHA1, true
	}
	return 0, false
}

func verifyTPM(st map[string]cbor.RawMessage, ad *AuthenticatorData, signed []byte) (*attestationResult, error) {
	var ver string
	if raw, ok := st["ver"]; !ok || cbor.Unmarshal(raw, &ver) != nil || ver != "2.0" {
		return nil, errors.New(`webauthn: TPM attestation version must be "2.0"`)
	}
	alg, err := stmtInt(st, "alg")
	if err != nil {
		return nil, err
	}
	sig, err := stmtBytes(st, "sig")
	if err != nil {
		return nil, err
	}
	certInfo, err := stmtBytes(st, "certInfo")
	if err != nil {
		return nil, err
	}
	pubArea, err := stmtBytes(st, "pubArea")
	if err != nil {
		return nil, err
	}
	chain, err := stmtChain(st)
	if err != nil || len(chain) == 0 {
		return nil, errors.New("webauthn: TPM attestation needs x5c (ECDAA is not supported)")
	}

	// pubArea (TPMT_PUBLIC) must describe the credential key.
	pr := &tpmReader{b: pubArea}
	typ := pr.u16()
	nameAlg := pr.u16()
	pr.u32()   // objectAttributes
	pr.sized() // authPolicy
	switch typ {
	case tpmAlgRSA:
		pr.u16() // symmetric
		pr.u16() // scheme
		pr.u16() // keyBits
		exp := pr.u32()
		n := pr.sized()
		if pr.err != nil {
			return nil, pr.err
		}
		if exp == 0 {
			exp = 65537
		}
		kp, ok := ad.Key.Public.(*rsa.PublicKey)
		if !ok || kp.E != int(exp) || kp.N.Cmp(new(big.Int).SetBytes(n)) != 0 {
			return nil, errors.New("webauthn: TPM pubArea does not match the credential key")
		}
	case tpmAlgECC:
		pr.u16() // symmetric
		pr.u16() // scheme
		curveID := pr.u16()
		pr.u16() // kdf
		x := pr.sized()
		y := pr.sized()
		if pr.err != nil {
			return nil, pr.err
		}
		kp, ok := ad.Key.Public.(*ecdsa.PublicKey)
		want := map[uint16]elliptic.Curve{3: elliptic.P256(), 4: elliptic.P384(), 5: elliptic.P521()}[curveID]
		if !ok || want == nil || kp.Curve != want || kp.X.Cmp(new(big.Int).SetBytes(x)) != 0 || kp.Y.Cmp(new(big.Int).SetBytes(y)) != 0 {
			return nil, errors.New("webauthn: TPM pubArea does not match the credential key")
		}
	default:
		return nil, fmt.Errorf("webauthn: TPM pubArea key type %#x", typ)
	}

	// certInfo (TPMS_ATTEST).
	cr := &tpmReader{b: certInfo}
	magic := cr.u32()
	atype := cr.u16()
	cr.sized() // qualifiedSigner
	extraData := cr.sized()
	cr.bytes(17) // clockInfo
	cr.bytes(8)  // firmwareVersion
	name := cr.sized()
	cr.sized() // qualifiedName
	if cr.err != nil {
		return nil, cr.err
	}
	if magic != tpmGenerated || atype != tpmStAttestCertify {
		return nil, errors.New("webauthn: TPM certInfo is not a TPM-generated certify structure")
	}
	h, ok := coseHash(alg)
	if !ok {
		return nil, fmt.Errorf("webauthn: TPM attestation alg %d", alg)
	}
	hh := h.New()
	hh.Write(signed)
	if !bytes.Equal(extraData, hh.Sum(nil)) {
		return nil, errors.New("webauthn: TPM extraData does not match the attestation data")
	}
	nh, ok := tpmHash(nameAlg)
	if !ok || len(name) < 2 || binary.BigEndian.Uint16(name) != nameAlg {
		return nil, errors.New("webauthn: TPM name has an unsupported or mismatched algorithm")
	}
	ph := nh.New()
	ph.Write(pubArea)
	if !bytes.Equal(name[2:], ph.Sum(nil)) {
		return nil, errors.New("webauthn: TPM name does not match pubArea")
	}

	leaf := chain[0]
	if err := cose.VerifyWith(leaf.PublicKey, alg, certInfo, sig, cose.ASN1); err != nil {
		return nil, fmt.Errorf("webauthn: TPM attestation signature: %w", err)
	}
	if leaf.Version != 3 {
		return nil, errors.New("webauthn: AIK certificate must be X.509 v3")
	}
	if len(leaf.Subject.Names) != 0 {
		return nil, errors.New("webauthn: AIK certificate subject must be empty")
	}
	hasSAN := false
	for _, e := range leaf.Extensions {
		if e.Id.Equal(oidSubjectAltName) {
			hasSAN = true
		}
	}
	if !hasSAN {
		return nil, errors.New("webauthn: AIK certificate has no subject alternative name")
	}
	eku := false
	for _, u := range leaf.UnknownExtKeyUsage {
		if u.Equal(oidTCGKpAIKCert) {
			eku = true
		}
	}
	if !eku {
		return nil, errors.New("webauthn: AIK certificate lacks the tcg-kp-AIKCertificate key usage")
	}
	if leaf.BasicConstraintsValid && leaf.IsCA {
		return nil, errors.New("webauthn: AIK certificate must not be a CA")
	}
	if err := checkAAGUIDExt(leaf, ad.AAGUID); err != nil {
		return nil, err
	}
	return &attestationResult{typ: AttestationAttCA, chain: chain}, nil
}
