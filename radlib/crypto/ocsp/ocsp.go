// Package ocsp parses and verifies OCSP responses (RFC 6960), such as the
// ones a TLS server staples to its handshake.
//
// # Quick start
//
//	resp, err := ocsp.ParseResponseForCert(der, leaf, issuer)
//	if err != nil {
//		return err
//	}
//	// Refuse a stale response: a captured "good" one could be replayed
//	// after the certificate was revoked (RFC 6960 3.2).
//	if err := resp.CheckFresh(time.Now(), 5*time.Minute); err != nil {
//		return err
//	}
//	if resp.Status == ocsp.Good {
//		// the certificate is not revoked
//	}
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package ocsp

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"time"
)

// Status is a certificate's revocation status.
type Status int

// Revocation statuses an OCSP responder reports.
const (
	Good Status = iota
	Revoked
	Unknown
)

// String returns the Status as readable text.
func (s Status) String() string {
	switch s {
	case Good:
		return "good"
	case Revoked:
		return "revoked"
	}
	return "unknown"
}

// Response is the answer for one certificate.
type Response struct {
	Status           Status
	SerialNumber     *big.Int
	ProducedAt       time.Time
	ThisUpdate       time.Time
	NextUpdate       time.Time // zero when absent
	RevokedAt        time.Time
	RevocationReason int // CRLReason, -1 when absent
}

// ResponseError is a non-successful OCSP response status.
type ResponseError struct{ Status int }

// Error returns the error message.
func (e ResponseError) Error() string {
	names := map[int]string{1: "malformed request", 2: "internal error", 3: "try later", 5: "signature required", 6: "unauthorized"}
	if n, ok := names[e.Status]; ok {
		return "ocsp: responder says " + n
	}
	return fmt.Sprintf("ocsp: responder status %d", e.Status)
}

var (
	oidBasic       = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 48, 1, 1}
	oidOCSPSigning = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 3, 9}
)

type responseASN1 struct {
	Status   asn1.Enumerated
	Response responseBytes `asn1:"explicit,tag:0,optional"`
}

type responseBytes struct {
	Type     asn1.ObjectIdentifier
	Response []byte
}

type basicResponse struct {
	TBS       asn1.RawValue
	SigAlg    pkix.AlgorithmIdentifier
	Signature asn1.BitString
	Certs     []asn1.RawValue `asn1:"explicit,tag:0,optional"`
}

type responseData struct {
	Raw         asn1.RawContent
	Version     int           `asn1:"optional,default:0,explicit,tag:0"`
	ByName      asn1.RawValue `asn1:"optional,explicit,tag:1"`
	ByKey       []byte        `asn1:"optional,explicit,tag:2"`
	ProducedAt  time.Time     `asn1:"generalized"`
	Responses   []singleResponse
	RespExtents []pkix.Extension `asn1:"explicit,tag:1,optional"`
}

type certID struct {
	HashAlg       pkix.AlgorithmIdentifier
	NameHash      []byte
	IssuerKeyHash []byte
	Serial        *big.Int
}

type singleResponse struct {
	CertID     certID
	Good       asn1.Flag     `asn1:"tag:0,optional"`
	Revoked    revokedInfo   `asn1:"tag:1,optional"`
	Unknown    asn1.Flag     `asn1:"tag:2,optional"`
	ThisUpdate time.Time     `asn1:"generalized"`
	NextUpdate time.Time     `asn1:"generalized,explicit,tag:0,optional"`
	Extensions asn1.RawValue `asn1:"explicit,tag:1,optional"`
}

type revokedInfo struct {
	RevocationTime time.Time       `asn1:"generalized"`
	Reason         asn1.Enumerated `asn1:"explicit,tag:0,optional,default:-1"`
}

// ErrStale is the error of CheckFresh for a response that is not current.
//
// Experimental: new in 1.2 with CheckFresh.
var ErrStale = errors.New("ocsp: response is not current")

// CheckFresh reports whether the response is current at now, usually
// time.Now(): its ThisUpdate is not after now and its NextUpdate, the time
// by which the responder has a newer answer, is not before now. A clock may
// be off by skew in either direction; a few minutes is usual, and a
// negative skew counts as none. Otherwise the error matches ErrStale and
// says which time is off. So do a nil Response, one without ThisUpdate and
// one whose NextUpdate is before its ThisUpdate.
//
// A response without NextUpdate has no end: the responder always has a
// newer answer (RFC 6960 4.2.2.1), and CheckFresh only refuses it for a
// ThisUpdate in the future. Compare its ThisUpdate with the oldest answer
// the program accepts, or refuse it.
//
// Experimental: new in 1.2. The treatment of a response without NextUpdate
// may change.
func (r *Response) CheckFresh(now time.Time, skew time.Duration) error {
	skew = max(skew, 0)
	switch {
	case r == nil || r.ThisUpdate.IsZero():
		return fmt.Errorf("%w: no time of this update", ErrStale)
	case r.ThisUpdate.After(now.Add(skew)):
		return fmt.Errorf("%w: it is from %s, which is still to come", ErrStale, stamp(r.ThisUpdate))
	case r.NextUpdate.IsZero():
		return nil
	case r.NextUpdate.Before(r.ThisUpdate):
		return fmt.Errorf("%w: its next update, %s, is before this one", ErrStale, stamp(r.NextUpdate))
	case r.NextUpdate.Before(now.Add(-skew)):
		return fmt.Errorf("%w: a newer one was due %s", ErrStale, stamp(r.NextUpdate))
	}
	return nil
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// timeNow is replaced in tests.
var timeNow = time.Now

var sigAlgs = []struct {
	oid asn1.ObjectIdentifier
	alg x509.SignatureAlgorithm
}{
	{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 5}, x509.SHA1WithRSA},
	{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}, x509.SHA256WithRSA},
	{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 12}, x509.SHA384WithRSA},
	{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 13}, x509.SHA512WithRSA},
	{asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 1}, x509.ECDSAWithSHA1},
	{asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}, x509.ECDSAWithSHA256},
	{asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 3}, x509.ECDSAWithSHA384},
	{asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 4}, x509.ECDSAWithSHA512},
	{asn1.ObjectIdentifier{1, 3, 101, 112}, x509.PureEd25519},
}

var hashAlgs = []struct {
	oid asn1.ObjectIdentifier
	h   crypto.Hash
}{
	{asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}, crypto.SHA1},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}, crypto.SHA256},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}, crypto.SHA384},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}, crypto.SHA512},
}

// ParseResponseForCert parses a DER OCSP response, picks the entry for
// cert and checks the signature: by issuer itself, or by a responder
// certificate in the response that issuer signed for OCSP signing.
// It does not compare ThisUpdate and NextUpdate with the current time,
// so that saved responses can still be read: before trusting the status,
// the caller must check that the response is current, with CheckFresh as
// the package example shows, or an old response replayed by an attacker is
// accepted.
func ParseResponseForCert(der []byte, cert, issuer *x509.Certificate) (*Response, error) {
	if cert == nil || issuer == nil {
		return nil, errors.New("ocsp: missing certificate or issuer")
	}
	var r responseASN1
	rest, err := asn1.Unmarshal(der, &r)
	if err != nil {
		return nil, fmt.Errorf("ocsp: %w", err)
	}
	if len(rest) != 0 {
		return nil, errors.New("ocsp: trailing data")
	}
	if r.Status != 0 {
		return nil, ResponseError{int(r.Status)}
	}
	if !r.Response.Type.Equal(oidBasic) {
		return nil, errors.New("ocsp: not a basic OCSP response")
	}
	var b basicResponse
	if _, err := asn1.Unmarshal(r.Response.Response, &b); err != nil {
		return nil, fmt.Errorf("ocsp: %w", err)
	}
	var rd responseData
	if _, err := asn1.Unmarshal(b.TBS.FullBytes, &rd); err != nil {
		return nil, fmt.Errorf("ocsp: %w", err)
	}
	alg := x509.UnknownSignatureAlgorithm
	for _, s := range sigAlgs {
		if s.oid.Equal(b.SigAlg.Algorithm) {
			alg = s.alg
		}
	}
	if alg == x509.UnknownSignatureAlgorithm {
		return nil, fmt.Errorf("ocsp: unsupported signature algorithm %v", b.SigAlg.Algorithm)
	}
	// The response is signed either by the issuer itself or by a responder
	// the issuer delegated to: a certificate in the response that the
	// issuer signed directly, that carries id-kp-OCSPSigning and that is
	// currently valid (RFC 6960 4.2.2.2).
	sig := b.Signature.RightAlign()
	sigErr := issuer.CheckSignature(alg, b.TBS.FullBytes, sig)
	if sigErr != nil {
		var authErr error
		now := timeNow()
		for i, raw := range b.Certs {
			if i >= 8 {
				break
			}
			rc, err := x509.ParseCertificate(raw.FullBytes)
			if err != nil {
				if authErr == nil {
					authErr = fmt.Errorf("ocsp: responder certificate: %w", err)
				}
				continue
			}
			if bytes.Equal(rc.Raw, issuer.Raw) {
				continue
			}
			// Check that the issuer signed rc before using rc's key: the
			// issuer's key is trusted, rc's is attacker-chosen and may be
			// huge (#303).
			if err := rc.CheckSignatureFrom(issuer); err != nil {
				if authErr == nil {
					authErr = fmt.Errorf("ocsp: responder certificate not signed by the issuer: %w", err)
				}
				continue
			}
			if err := rc.CheckSignature(alg, b.TBS.FullBytes, sig); err != nil {
				continue // not the signer
			}
			delegated := false
			for _, eku := range rc.ExtKeyUsage {
				if eku == x509.ExtKeyUsageOCSPSigning {
					delegated = true
				}
			}
			if !delegated {
				authErr = errors.New("ocsp: responder certificate is not authorized for OCSP signing")
				continue
			}
			if now.Before(rc.NotBefore) || now.After(rc.NotAfter) {
				authErr = errors.New("ocsp: responder certificate has expired or is not yet valid")
				continue
			}
			sigErr, authErr = nil, nil
			break
		}
		if authErr != nil {
			return nil, authErr
		}
		if sigErr != nil {
			return nil, fmt.Errorf("ocsp: bad signature: %w", sigErr)
		}
	}
	for _, sr := range rd.Responses {
		if sr.CertID.Serial == nil || sr.CertID.Serial.Cmp(cert.SerialNumber) != 0 {
			continue
		}
		var h crypto.Hash
		for _, ha := range hashAlgs {
			if ha.oid.Equal(sr.CertID.HashAlg.Algorithm) {
				h = ha.h
			}
		}
		if h == 0 || !h.Available() {
			continue
		}
		nh := h.New()
		nh.Write(issuer.RawSubject)
		var spki struct {
			Alg pkix.AlgorithmIdentifier
			Key asn1.BitString
		}
		if _, err := asn1.Unmarshal(issuer.RawSubjectPublicKeyInfo, &spki); err != nil {
			return nil, fmt.Errorf("ocsp: issuer key: %w", err)
		}
		kh := h.New()
		kh.Write(spki.Key.RightAlign())
		if !bytes.Equal(nh.Sum(nil), sr.CertID.NameHash) || !bytes.Equal(kh.Sum(nil), sr.CertID.IssuerKeyHash) {
			continue
		}
		out := &Response{SerialNumber: sr.CertID.Serial, ProducedAt: rd.ProducedAt, ThisUpdate: sr.ThisUpdate, NextUpdate: sr.NextUpdate, RevocationReason: -1}
		switch {
		case bool(sr.Good):
			out.Status = Good
		case bool(sr.Unknown):
			out.Status = Unknown
		default:
			out.Status = Revoked
			out.RevokedAt = sr.Revoked.RevocationTime
			out.RevocationReason = int(sr.Revoked.Reason)
		}
		return out, nil
	}
	return nil, errors.New("ocsp: no response for this certificate")
}
