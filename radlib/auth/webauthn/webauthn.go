// Package webauthn is the relying party (server) side of Web
// Authentication Level 3: passkeys and security keys. It makes the options
// for navigator.credentials.create() and get(), and verifies the
// responses, including the none, packed, fido-u2f, apple, android-key and
// tpm attestation formats.
//
// The options marshal to the JSON that the browser's
// PublicKeyCredential.parseCreationOptionsFromJSON and
// parseRequestOptionsFromJSON accept, and the Finish methods take what
// credential.toJSON() produces, so the web page needs only a few lines:
//
//	const opts = PublicKeyCredential.parseCreationOptionsFromJSON(await (await fetch("/register/begin")).json());
//	const cred = await navigator.credentials.create({publicKey: opts});
//	await fetch("/register/finish", {method: "POST", body: JSON.stringify(cred.toJSON())});
//
// Store the Session between Begin and Finish (in a server-side session or
// an encrypted and authenticated cookie; it is JSON-serializable) and the
// returned Credential in your user database. A Session is for one
// ceremony: delete it as soon as Finish returns, whatever the result, so
// a captured response cannot be replayed against it. A session kept only
// in a cookie cannot be deleted on the server, so prefer server-side
// storage, or remember used challenges until they expire.
//
// Attestation trust is optional: set RelyingParty.AttestationRoots to
// require that attestation certificates chain to known roots. The FIDO
// Metadata Service is not consulted.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package webauthn

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/cose"
	"git.radon.win/radon/radgo/radlib/encoding/cbor"
)

// RelyingParty holds the site's WebAuthn settings.
type RelyingParty struct {
	// ID is the RP ID: the site's registrable domain or a host under it,
	// such as "example.com". Credentials are scoped to it.
	ID string
	// Name is shown by some authenticators.
	Name string
	// Origins lists the accepted origins, such as "https://example.com".
	// Required.
	Origins []string
	// AllowCrossOrigin accepts ceremonies run in cross-origin iframes. With
	// TopOrigins set, the top-level origin must be one of them.
	AllowCrossOrigin bool
	TopOrigins       []string

	// Algorithms lists the accepted COSE algorithms in order of
	// preference; empty means ES256, EdDSA, RS256 and PS256.
	Algorithms []int
	// Timeout for ceremonies (default 5 minutes).
	Timeout time.Duration
	// AttestationRoots, when set, must anchor the certificate chain of
	// every attestation that has one ("basic", "attca", "anonca").
	// Self and none attestations are still accepted unless
	// RequireTrustedAttestation is set.
	AttestationRoots *x509.CertPool
	// RequireTrustedAttestation rejects self and none attestation.
	RequireTrustedAttestation bool
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

func (rp *RelyingParty) now() time.Time {
	if rp.Now != nil {
		return rp.Now()
	}
	return time.Now()
}

func (rp *RelyingParty) algorithms() []int {
	if len(rp.Algorithms) > 0 {
		return rp.Algorithms
	}
	return []int{cose.ES256, cose.EdDSA, cose.RS256, cose.PS256}
}

func (rp *RelyingParty) timeout() time.Duration {
	if rp.Timeout > 0 {
		return rp.Timeout
	}
	return 5 * time.Minute
}

// User identifies an account. ID is an opaque handle of up to 64 bytes;
// never use an email address or other personal data for it.
type User struct {
	ID          Bytes  `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// Credential is a registered credential, to store with the user.
type Credential struct {
	ID        Bytes  `json:"id"`
	PublicKey Bytes  `json:"publicKey"` // COSE_Key
	Algorithm int    `json:"alg"`
	SignCount uint32 `json:"signCount"`
	// UserID is the user handle the credential was created for.
	UserID     Bytes    `json:"userId,omitempty"`
	Transports []string `json:"transports,omitempty"`
	AAGUID     Bytes    `json:"aaguid,omitempty"`
	// BackupEligible says the credential can be synced (a multi-device
	// passkey); it never changes. BackedUp is its current backup state.
	BackupEligible bool `json:"backupEligible"`
	BackedUp       bool `json:"backedUp"`
	UserVerified   bool `json:"userVerified"`
	// AttestationFormat and AttestationType record how the authenticator
	// proved its origin; AttestationChain holds its certificates (DER).
	AttestationFormat string  `json:"attestationFormat,omitempty"`
	AttestationType   string  `json:"attestationType,omitempty"`
	AttestationChain  []Bytes `json:"attestationChain,omitempty"`
	// Attachment is "platform" or "cross-platform" when the client said.
	Attachment string    `json:"attachment,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt,omitempty"`
}

// Descriptor returns the credential descriptor for allow and exclude
// lists.
func (c *Credential) Descriptor() CredentialDescriptor {
	return CredentialDescriptor{Type: "public-key", ID: c.ID, Transports: c.Transports}
}

// CredentialDescriptor is PublicKeyCredentialDescriptorJSON.
type CredentialDescriptor struct {
	Type       string   `json:"type"`
	ID         Bytes    `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

// Session is the state kept between Begin and Finish. Begin… fills every
// field it needs; a Session built or decoded by hand must keep them.
//
// Expires is required: a zero Expires (a Session made by hand, or decoded
// from JSON without "expires") is treated as already expired, and the
// Finish and Verify methods reject it with ErrSessionExpired. Before this
// was documented, a zero Expires meant the session never expired.
//
// AllowCredentials, when not empty, lists the only credential IDs
// FinishLogin and VerifyAssertion accept; it always applies, and a
// zero-length ID never matches it. UserID, when set, is the user the
// credential must belong to; that check (only) is skipped when the
// credential's UserID is empty.
type Session struct {
	Challenge        Bytes     `json:"challenge"`
	UserID           Bytes     `json:"userId,omitempty"`
	UserVerification string    `json:"userVerification"`
	AllowCredentials []Bytes   `json:"allowCredentials,omitempty"`
	Algorithms       []int     `json:"algorithms,omitempty"`
	Expires          time.Time `json:"expires"`
	Ceremony         string    `json:"ceremony"` // "create" or "get"
}

// User verification requirements.
const (
	UVRequired    = "required"
	UVPreferred   = "preferred"
	UVDiscouraged = "discouraged"
)

// RegistrationOptions tune BeginRegistration.
type RegistrationOptions struct {
	// UserVerification defaults to "preferred". With "required" the
	// response must have the UV flag.
	UserVerification string
	// ResidentKey: "required" makes a discoverable credential (a passkey
	// that works without typing a user name); default "preferred".
	ResidentKey string
	// Attachment limits authenticators to "platform" or "cross-platform".
	Attachment string
	// Attestation: "none" (default), "indirect", "direct" or "enterprise".
	Attestation string
	// Exclude lists the user's existing credentials, so an authenticator
	// is not registered twice.
	Exclude []Credential
	// Hints: "security-key", "client-device", "hybrid".
	Hints []string
	// Extensions are passed to the client as they are, such as
	// {"credProps": true}.
	Extensions map[string]any
}

// CreationOptions is PublicKeyCredentialCreationOptionsJSON.
type CreationOptions struct {
	RP struct {
		ID   string `json:"id,omitempty"`
		Name string `json:"name"`
	} `json:"rp"`
	User                   User                   `json:"user"`
	Challenge              Bytes                  `json:"challenge"`
	PubKeyCredParams       []CredentialParameter  `json:"pubKeyCredParams"`
	Timeout                int64                  `json:"timeout,omitempty"`
	ExcludeCredentials     []CredentialDescriptor `json:"excludeCredentials,omitempty"`
	AuthenticatorSelection AuthenticatorSelection `json:"authenticatorSelection"`
	Hints                  []string               `json:"hints,omitempty"`
	Attestation            string                 `json:"attestation,omitempty"`
	Extensions             map[string]any         `json:"extensions,omitempty"`
}

// CredentialParameter is PublicKeyCredentialParameters.
type CredentialParameter struct {
	Type string `json:"type"`
	Alg  int    `json:"alg"`
}

// AuthenticatorSelection is AuthenticatorSelectionCriteria.
type AuthenticatorSelection struct {
	AuthenticatorAttachment string `json:"authenticatorAttachment,omitempty"`
	ResidentKey             string `json:"residentKey,omitempty"`
	RequireResidentKey      bool   `json:"requireResidentKey"`
	UserVerification        string `json:"userVerification,omitempty"`
}

func newChallenge() Bytes {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// BeginRegistration makes the options for navigator.credentials.create()
// and the session to keep until FinishRegistration.
func (rp *RelyingParty) BeginRegistration(user User, opts *RegistrationOptions) (*CreationOptions, *Session, error) {
	if rp.ID == "" || len(rp.Origins) == 0 {
		return nil, nil, errors.New("webauthn: RelyingParty needs ID and Origins")
	}
	if len(user.ID) == 0 || len(user.ID) > 64 {
		return nil, nil, errors.New("webauthn: user ID must be 1 to 64 bytes")
	}
	if opts == nil {
		opts = &RegistrationOptions{}
	}
	uv := opts.UserVerification
	if uv == "" {
		uv = UVPreferred
	}
	rk := opts.ResidentKey
	if rk == "" {
		rk = "preferred"
	}
	co := &CreationOptions{User: user, Challenge: newChallenge(), Timeout: rp.timeout().Milliseconds(),
		Hints: opts.Hints, Attestation: opts.Attestation, Extensions: opts.Extensions}
	if co.Attestation == "" {
		co.Attestation = "none"
	}
	co.RP.ID, co.RP.Name = rp.ID, rp.Name
	if co.RP.Name == "" {
		co.RP.Name = rp.ID
	}
	for _, a := range rp.algorithms() {
		co.PubKeyCredParams = append(co.PubKeyCredParams, CredentialParameter{"public-key", a})
	}
	for i := range opts.Exclude {
		co.ExcludeCredentials = append(co.ExcludeCredentials, opts.Exclude[i].Descriptor())
	}
	co.AuthenticatorSelection = AuthenticatorSelection{AuthenticatorAttachment: opts.Attachment, ResidentKey: rk,
		RequireResidentKey: rk == "required", UserVerification: uv}
	s := &Session{Challenge: co.Challenge, UserID: user.ID, UserVerification: uv, Algorithms: rp.algorithms(),
		Expires: rp.now().Add(rp.timeout()), Ceremony: "create"}
	return co, s, nil
}

// RegistrationResponse is RegistrationResponseJSON, what
// PublicKeyCredential.toJSON() returns after create().
type RegistrationResponse struct {
	ID       string `json:"id"`
	RawID    Bytes  `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    Bytes    `json:"clientDataJSON"`
		AttestationObject Bytes    `json:"attestationObject"`
		Transports        []string `json:"transports,omitempty"`
	} `json:"response"`
	AuthenticatorAttachment string         `json:"authenticatorAttachment,omitempty"`
	ClientExtensionResults  map[string]any `json:"clientExtensionResults,omitempty"`
}

// FinishRegistration verifies a registration response (the JSON body the
// page posted) and returns the credential to store.
func (rp *RelyingParty) FinishRegistration(s *Session, body []byte) (*Credential, error) {
	var r RegistrationResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("webauthn: registration response: %v", err)
	}
	if r.Type != "public-key" {
		return nil, errors.New(`webauthn: credential type is not "public-key"`)
	}
	c, err := rp.VerifyRegistration(s, r.Response.ClientDataJSON, r.Response.AttestationObject)
	if err != nil {
		return nil, err
	}
	if len(r.RawID) > 0 && subtle.ConstantTimeCompare(r.RawID, c.ID) != 1 {
		return nil, errors.New("webauthn: rawId does not match the attested credential ID")
	}
	c.Transports = r.Response.Transports
	c.Attachment = r.AuthenticatorAttachment
	return c, nil
}

func (rp *RelyingParty) checkClientData(s *Session, raw []byte, typ string) error {
	if s == nil || s.Ceremony == "" {
		return errors.New("webauthn: no session")
	}
	if s.Ceremony != typ {
		return fmt.Errorf("webauthn: session is for a %q ceremony", s.Ceremony)
	}
	// WebAuthn asks for at least 16 random bytes. Without this check a
	// session that lost its challenge would match an empty one.
	if len(s.Challenge) < 16 {
		return errors.New("webauthn: session has no challenge")
	}
	// A zero Expires is rejected rather than treated as "never": Begin…
	// always sets it, so a session without one was built or stored wrongly.
	if s.Expires.IsZero() {
		return fmt.Errorf("%w (session has no expiry)", ErrSessionExpired)
	}
	if rp.now().After(s.Expires) {
		return ErrSessionExpired
	}
	var cd ClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return fmt.Errorf("webauthn: clientDataJSON: %v", err)
	}
	if cd.Type != "webauthn."+typ {
		return fmt.Errorf("webauthn: clientData type %q", cd.Type)
	}
	ch, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil || subtle.ConstantTimeCompare(ch, s.Challenge) != 1 {
		return ErrChallenge
	}
	if !contains(rp.Origins, cd.Origin) {
		return fmt.Errorf("%w: %q", ErrOrigin, cd.Origin)
	}
	if cd.CrossOrigin || cd.TopOrigin != "" {
		if !rp.AllowCrossOrigin {
			return fmt.Errorf("%w: cross-origin ceremony", ErrOrigin)
		}
		if cd.TopOrigin != "" && len(rp.TopOrigins) > 0 && !contains(rp.TopOrigins, cd.TopOrigin) {
			return fmt.Errorf("%w: top origin %q", ErrOrigin, cd.TopOrigin)
		}
	}
	if cd.TokenBinding != nil && cd.TokenBinding.Status == "present" {
		return errors.New("webauthn: token binding is not supported")
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func (rp *RelyingParty) checkAuthData(ad *AuthenticatorData, uv string) error {
	want := sha256.Sum256([]byte(rp.ID))
	if subtle.ConstantTimeCompare(ad.RPIDHash[:], want[:]) != 1 {
		return errors.New("webauthn: RP ID hash mismatch")
	}
	if !ad.UserPresent() {
		return errors.New("webauthn: user presence flag not set")
	}
	if uv == UVRequired && !ad.UserVerified() {
		return errors.New("webauthn: user verification required but not performed")
	}
	return nil
}

// VerifyRegistration verifies the parts of a registration response. Use
// it when the response does not arrive as WebAuthn JSON.
func (rp *RelyingParty) VerifyRegistration(s *Session, clientDataJSON, attObj []byte) (*Credential, error) {
	if err := rp.checkClientData(s, clientDataJSON, "create"); err != nil {
		return nil, err
	}
	var obj attestationObject
	if err := cbor.Unmarshal(attObj, &obj); err != nil {
		return nil, fmt.Errorf("webauthn: attestationObject: %w", err)
	}
	ad, err := ParseAuthenticatorData(obj.AuthData)
	if err != nil {
		return nil, err
	}
	if err := rp.checkAuthData(ad, s.UserVerification); err != nil {
		return nil, err
	}
	if ad.Key == nil {
		return nil, errors.New("webauthn: registration without attested credential data")
	}
	algs := s.Algorithms
	if len(algs) == 0 {
		algs = rp.algorithms()
	}
	if ad.Key.Algorithm == 0 {
		return nil, errors.New("webauthn: credential public key has no alg")
	}
	ok := false
	for _, a := range algs {
		if a == ad.Key.Algorithm {
			ok = true
		}
	}
	if !ok {
		return nil, fmt.Errorf("webauthn: credential algorithm %d was not offered", ad.Key.Algorithm)
	}
	cdh := sha256.Sum256(clientDataJSON)
	res, err := verifyAttestation(&obj, ad, cdh[:])
	if err != nil {
		return nil, err
	}
	if err := rp.checkTrust(res); err != nil {
		return nil, err
	}
	c := &Credential{
		ID: ad.CredentialID, PublicKey: ad.PublicKey, Algorithm: ad.Key.Algorithm, SignCount: ad.SignCount,
		UserID: s.UserID, AAGUID: ad.AAGUID, BackupEligible: ad.BackupEligible(), BackedUp: ad.BackedUp(),
		UserVerified: ad.UserVerified(), AttestationFormat: obj.Fmt, AttestationType: res.typ, CreatedAt: rp.now(),
	}
	for _, cert := range res.chain {
		c.AttestationChain = append(c.AttestationChain, cert.Raw)
	}
	return c, nil
}

func (rp *RelyingParty) checkTrust(res *attestationResult) error {
	if len(res.chain) == 0 {
		if rp.RequireTrustedAttestation {
			return fmt.Errorf("webauthn: %s attestation is not trusted", res.typ)
		}
		return nil
	}
	if rp.AttestationRoots == nil {
		if rp.RequireTrustedAttestation {
			return errors.New("webauthn: RequireTrustedAttestation needs AttestationRoots")
		}
		return nil
	}
	inter := x509.NewCertPool()
	for _, c := range res.chain[1:] {
		inter.AddCert(c)
	}
	leaf := res.chain[0]
	if res.typ == AttestationAttCA {
		// TPM AIK certificates carry a critical subject alternative name
		// with TPM attributes that crypto/x509 does not parse; its
		// presence was checked during attestation.
		l := *leaf
		l.UnhandledCriticalExtensions = nil
		for _, oid := range leaf.UnhandledCriticalExtensions {
			if !oid.Equal(oidSubjectAltName) {
				l.UnhandledCriticalExtensions = append(l.UnhandledCriticalExtensions, oid)
			}
		}
		leaf = &l
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots: rp.AttestationRoots, Intermediates: inter, CurrentTime: rp.now(),
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return fmt.Errorf("webauthn: attestation certificate is not trusted: %v", err)
	}
	return nil
}

// LoginOptions tune BeginLogin.
type LoginOptions struct {
	// UserVerification defaults to "preferred".
	UserVerification string
	// Allow lists the user's credentials. Leave it empty for a
	// discoverable-credential (passkey) sign-in where the user is not known
	// yet.
	Allow      []Credential
	Hints      []string
	Extensions map[string]any
}

// RequestOptions is PublicKeyCredentialRequestOptionsJSON.
type RequestOptions struct {
	Challenge        Bytes                  `json:"challenge"`
	Timeout          int64                  `json:"timeout,omitempty"`
	RPID             string                 `json:"rpId,omitempty"`
	AllowCredentials []CredentialDescriptor `json:"allowCredentials,omitempty"`
	UserVerification string                 `json:"userVerification,omitempty"`
	Hints            []string               `json:"hints,omitempty"`
	Extensions       map[string]any         `json:"extensions,omitempty"`
}

// BeginLogin makes the options for navigator.credentials.get() and the
// session to keep until FinishLogin.
func (rp *RelyingParty) BeginLogin(opts *LoginOptions) (*RequestOptions, *Session, error) {
	if rp.ID == "" || len(rp.Origins) == 0 {
		return nil, nil, errors.New("webauthn: RelyingParty needs ID and Origins")
	}
	if opts == nil {
		opts = &LoginOptions{}
	}
	uv := opts.UserVerification
	if uv == "" {
		uv = UVPreferred
	}
	ro := &RequestOptions{Challenge: newChallenge(), Timeout: rp.timeout().Milliseconds(), RPID: rp.ID,
		UserVerification: uv, Hints: opts.Hints, Extensions: opts.Extensions}
	s := &Session{Challenge: ro.Challenge, UserVerification: uv, Expires: rp.now().Add(rp.timeout()), Ceremony: "get"}
	for i := range opts.Allow {
		ro.AllowCredentials = append(ro.AllowCredentials, opts.Allow[i].Descriptor())
		s.AllowCredentials = append(s.AllowCredentials, opts.Allow[i].ID)
	}
	if len(opts.Allow) > 0 {
		s.UserID = opts.Allow[0].UserID
	}
	return ro, s, nil
}

// AuthenticationResponse is AuthenticationResponseJSON, what
// PublicKeyCredential.toJSON() returns after get().
type AuthenticationResponse struct {
	ID       string `json:"id"`
	RawID    Bytes  `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    Bytes `json:"clientDataJSON"`
		AuthenticatorData Bytes `json:"authenticatorData"`
		Signature         Bytes `json:"signature"`
		UserHandle        Bytes `json:"userHandle,omitempty"`
	} `json:"response"`
	AuthenticatorAttachment string         `json:"authenticatorAttachment,omitempty"`
	ClientExtensionResults  map[string]any `json:"clientExtensionResults,omitempty"`
}

// CredentialLookup finds a stored credential by ID. userHandle is the
// user ID the authenticator returned (always set for discoverable
// credentials); the lookup should check that the credential belongs to
// that user, or return the user's credential found by handle.
type CredentialLookup func(credentialID, userHandle []byte) (*Credential, error)

// CredentialLookupContext is a CredentialLookup that takes the context
// of the FinishLoginContext call, for a lookup that blocks on a database
// or the network. It has the same contract as CredentialLookup.
type CredentialLookupContext func(ctx context.Context, credentialID, userHandle []byte) (*Credential, error)

// ErrPossibleClone is returned with the updated credential when the
// signature counter did not increase, which can mean the authenticator was
// cloned. Deciding what to do is up to the RP; many log it and carry on,
// since some authenticators never count.
var ErrPossibleClone = errors.New("webauthn: signature counter did not increase (possible cloned authenticator)")

// ErrSessionExpired is wrapped by the Finish and Verify methods when the
// Session's Expires has passed or is zero. The ceremony must be started
// again with Begin…; the response itself may be fine.
var ErrSessionExpired = errors.New("webauthn: ceremony timed out")

// ErrChallenge is returned by the Finish and Verify methods when the
// response's challenge is not the Session's: a stale or replayed
// response, or one for another session.
var ErrChallenge = errors.New("webauthn: challenge mismatch")

// ErrOrigin is wrapped by the Finish and Verify methods when the
// response's origin (or top origin) is not one the RelyingParty allows,
// or when it comes from a cross-origin ceremony and AllowCrossOrigin is
// false.
var ErrOrigin = errors.New("webauthn: origin not allowed")

// ErrUnknownCredential is wrapped by FinishLogin and VerifyAssertion when
// the credential is not one the session allows (it is not in
// Session.AllowCredentials) or the lookup found no credential.
var ErrUnknownCredential = errors.New("webauthn: unknown credential")

// FinishLogin verifies an authentication response and returns the
// credential with its counters and flags updated; store it again. On
// ErrPossibleClone the credential is returned too.
//
// With a non-empty s.AllowCredentials the response's credential ID must be
// in it (checked before lookup is called; the error wraps
// ErrUnknownCredential). With an empty list (a discoverable, passkey
// sign-in) the response must carry a user handle, and the credential's
// UserID must match it; that check is skipped when the stored
// credential's UserID is empty. When both s.UserID and the credential's
// UserID are set they must be equal (checked by VerifyAssertion). A nil s
// is an error, as in VerifyAssertion. A nil credential from lookup also wraps
// ErrUnknownCredential. An expired session, or one with a zero Expires,
// gives an error wrapping ErrSessionExpired. The rest is checked by
// VerifyAssertion.
//
// FinishLogin is FinishLoginContext with context.Background().
func (rp *RelyingParty) FinishLogin(s *Session, body []byte, lookup CredentialLookup) (*Credential, error) {
	var lc CredentialLookupContext
	if lookup != nil {
		lc = func(_ context.Context, id, userHandle []byte) (*Credential, error) { return lookup(id, userHandle) }
	}
	return rp.FinishLoginContext(context.Background(), s, body, lc)
}

// FinishLoginContext is FinishLogin with a context, passed to lookup.
// ctx is checked before lookup is called and again before the assertion
// is verified; once it is done, FinishLoginContext returns an error
// wrapping ctx.Err() and no credential, so a lookup that returns late
// cannot complete a login after its deadline.
func (rp *RelyingParty) FinishLoginContext(ctx context.Context, s *Session, body []byte, lookup CredentialLookupContext) (*Credential, error) {
	if s == nil {
		return nil, errors.New("webauthn: no session")
	}
	var r AuthenticationResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("webauthn: authentication response: %v", err)
	}
	if r.Type != "public-key" {
		return nil, errors.New(`webauthn: credential type is not "public-key"`)
	}
	id := []byte(r.RawID)
	if len(id) == 0 {
		var err error
		if id, err = decodeB64(r.ID); err != nil {
			return nil, err
		}
	}
	// The allow list is checked again in VerifyAssertion; checking it here
	// too keeps an ID the session does not allow away from lookup.
	if len(s.AllowCredentials) > 0 {
		if err := checkAllowed(s, id); err != nil {
			return nil, err
		}
	} else if len(r.Response.UserHandle) == 0 {
		return nil, errors.New("webauthn: discoverable sign-in without a user handle")
	}
	if lookup == nil {
		return nil, errors.New("webauthn: no credential lookup")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("webauthn: login: %w", err)
	}
	cred, err := lookup(ctx, id, r.Response.UserHandle)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("webauthn: login: %w", err)
	}
	if err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, ErrUnknownCredential
	}
	if subtle.ConstantTimeCompare(cred.ID, id) != 1 {
		return nil, errors.New("webauthn: lookup returned a different credential")
	}
	if len(r.Response.UserHandle) > 0 && len(cred.UserID) > 0 && subtle.ConstantTimeCompare(cred.UserID, r.Response.UserHandle) != 1 {
		return nil, errors.New("webauthn: user handle does not own the credential")
	}
	// The session's user (s.UserID) is checked in VerifyAssertion.
	return rp.VerifyAssertion(s, cred, r.Response.ClientDataJSON, r.Response.AuthenticatorData, r.Response.Signature)
}

// checkAllowed reports whether id is in s.AllowCredentials; an empty list
// allows any ID. With a non-empty list a zero-length ID is rejected, so an
// empty entry (a session stored with a lost ID) cannot match a credential
// stored with an empty ID.
func checkAllowed(s *Session, id []byte) error {
	if len(s.AllowCredentials) == 0 {
		return nil
	}
	found := false
	for _, a := range s.AllowCredentials {
		if len(id) > 0 && subtle.ConstantTimeCompare(a, id) == 1 {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%w: credential is not in the allowed list", ErrUnknownCredential)
	}
	return nil
}

// VerifyAssertion verifies the parts of an authentication response against
// a stored credential and returns an updated copy of it. Use it when the
// response does not arrive as WebAuthn JSON. On ErrPossibleClone the
// updated credential is returned too.
//
// Besides the client data, authenticator data and signature, it checks the
// credential against the session as FinishLogin does:
//
//   - When s.AllowCredentials is not empty, cred.ID must be in it, or the
//     error wraps ErrUnknownCredential. A zero-length cred.ID is never in
//     it. An empty list (a discoverable,
//     passkey sign-in) accepts any credential.
//   - When both s.UserID and cred.UserID are set they must be equal. When
//     either is empty (a usernameless sign-in, or a credential stored
//     without a user ID) the check is skipped.
//
// It cannot see the user handle the authenticator returned, so for a
// discoverable sign-in the caller must find cred by that handle and check
// that the credential belongs to it; FinishLogin does this. A nil cred is
// an error. An expired session, or one with a zero Expires, gives an error
// wrapping ErrSessionExpired.
func (rp *RelyingParty) VerifyAssertion(s *Session, cred *Credential, clientDataJSON, authData, sig []byte) (*Credential, error) {
	if err := rp.checkClientData(s, clientDataJSON, "get"); err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, errors.New("webauthn: no credential")
	}
	if err := checkAllowed(s, cred.ID); err != nil {
		return nil, err
	}
	if len(s.UserID) > 0 && len(cred.UserID) > 0 && subtle.ConstantTimeCompare(cred.UserID, s.UserID) != 1 {
		return nil, errors.New("webauthn: credential belongs to another user")
	}
	ad, err := ParseAuthenticatorData(authData)
	if err != nil {
		return nil, err
	}
	if ad.Flags&FlagAttestedData != 0 {
		return nil, errors.New("webauthn: assertion carries attested credential data")
	}
	if err := rp.checkAuthData(ad, s.UserVerification); err != nil {
		return nil, err
	}
	key, err := cose.ParseKey(cred.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("webauthn: stored public key: %w", err)
	}
	alg := cred.Algorithm
	if alg == 0 {
		alg = key.Algorithm
	}
	cdh := sha256.Sum256(clientDataJSON)
	signed := append(append([]byte(nil), authData...), cdh[:]...)
	if err := key.Verify(alg, signed, sig, cose.ASN1); err != nil {
		return nil, fmt.Errorf("webauthn: assertion signature: %w", err)
	}
	if ad.BackupEligible() != cred.BackupEligible {
		return nil, errors.New("webauthn: backup eligibility changed")
	}
	out := *cred
	out.BackedUp = ad.BackedUp()
	out.UserVerified = ad.UserVerified()
	out.LastUsedAt = rp.now()
	if ad.SignCount != 0 || cred.SignCount != 0 {
		if ad.SignCount <= cred.SignCount {
			return &out, ErrPossibleClone
		}
	}
	out.SignCount = ad.SignCount
	return &out, nil
}
