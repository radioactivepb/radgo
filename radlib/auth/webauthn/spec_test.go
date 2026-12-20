package webauthn

import (
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/crypto/cose"
)

type specCase struct {
	Title        string            `json:"title"`
	Registration map[string]string `json:"registration"`
	Auth         map[string]string `json:"authentication"`
}

func loadSpec(t *testing.T) (*RelyingParty, []specCase) {
	b, err := os.ReadFile("testdata/spec_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		CA    string     `json:"attestation_ca_cert"`
		Cases []specCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(hx(v.CA))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	rp := &RelyingParty{
		ID: "example.org", Origins: []string{"https://example.org"},
		AllowCrossOrigin: true, TopOrigins: []string{"https://example.com"},
		Algorithms:       []int{cose.ES256, cose.ES384, cose.ES512, cose.EdDSA, cose.RS256, cose.PS256},
		AttestationRoots: roots,
		Now:              func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) },
	}
	return rp, v.Cases
}

func hx(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

// The test vectors of WebAuthn Level 3 section 16 (W3C Document License),
// extracted by testdata/extract.py.
func TestSpecVectors(t *testing.T) {
	rp, cases := loadSpec(t)
	formats := map[string]bool{}
	for _, c := range cases {
		t.Run(c.Title, func(t *testing.T) {
			r, a := c.Registration, c.Auth
			s := &Session{Challenge: hx(r["challenge"]), UserVerification: UVPreferred, Ceremony: "create", Expires: rp.now().Add(time.Minute)}
			cred, err := rp.VerifyRegistration(s, hx(r["clientDataJSON"]), hx(r["attestationObject"]))
			if strings.Contains(c.Title, "Ed448") {
				if !errors.Is(err, cose.ErrUnsupported) {
					t.Fatalf("Ed448: got %v, want ErrUnsupported", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if hex.EncodeToString(cred.ID) != r["credential_id"] || hex.EncodeToString(cred.AAGUID) != r["aaguid"] {
				t.Fatalf("credential id/aaguid %x %x", cred.ID, cred.AAGUID)
			}
			formats[cred.AttestationFormat+"/"+cred.AttestationType] = true
			// Wrong challenge, RP ID and origin all fail.
			bad := *s
			bad.Challenge = hx(a["challenge"])
			if _, err := rp.VerifyRegistration(&bad, hx(r["clientDataJSON"]), hx(r["attestationObject"])); err == nil {
				t.Fatal("wrong challenge accepted")
			}
			rp2 := *rp
			rp2.ID = "example.com"
			if _, err := rp2.VerifyRegistration(s, hx(r["clientDataJSON"]), hx(r["attestationObject"])); err == nil {
				t.Fatal("wrong RP ID accepted")
			}
			rp3 := *rp
			rp3.Origins = []string{"https://example.com"}
			if _, err := rp3.VerifyRegistration(s, hx(r["clientDataJSON"]), hx(r["attestationObject"])); err == nil {
				t.Fatal("wrong origin accepted")
			}
			// Attestation chains that do not reach the roots are refused.
			if len(cred.AttestationChain) > 0 {
				rp4 := *rp
				rp4.AttestationRoots = x509.NewCertPool()
				if _, err := rp4.VerifyRegistration(s, hx(r["clientDataJSON"]), hx(r["attestationObject"])); err == nil {
					t.Fatal("untrusted attestation accepted")
				}
			}
			if cred.AttestationType == AttestationNone || cred.AttestationType == AttestationSelf {
				rp5 := *rp
				rp5.RequireTrustedAttestation = true
				if _, err := rp5.VerifyRegistration(s, hx(r["clientDataJSON"]), hx(r["attestationObject"])); err == nil {
					t.Fatal("untrusted attestation type accepted")
				}
			}

			as := &Session{Challenge: hx(a["challenge"]), UserVerification: UVPreferred, Ceremony: "get", Expires: rp.now().Add(time.Minute)}
			upd, err := rp.VerifyAssertion(as, cred, hx(a["clientDataJSON"]), hx(a["authenticatorData"]), hx(a["signature"]))
			if err != nil && !errors.Is(err, ErrPossibleClone) {
				t.Fatal(err)
			}
			if upd == nil {
				t.Fatal("no credential returned")
			}
			sig := hx(a["signature"])
			sig[len(sig)/2] ^= 1
			if _, err := rp.VerifyAssertion(as, cred, hx(a["clientDataJSON"]), hx(a["authenticatorData"]), sig); err == nil {
				t.Fatal("tampered signature accepted")
			}
			if _, err := rp.VerifyAssertion(s, cred, hx(a["clientDataJSON"]), hx(a["authenticatorData"]), hx(a["signature"])); err == nil {
				t.Fatal("registration session accepted for sign-in")
			}
		})
	}
	for _, f := range []string{"none/none", "packed/self", "packed/basic", "tpm/attca", "android-key/basic", "apple/anonca", "fido-u2f/basic"} {
		if !formats[f] {
			t.Errorf("format %s not covered", f)
		}
	}
}
