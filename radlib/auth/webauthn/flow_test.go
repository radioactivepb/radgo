package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/cose"
	"git.radon.win/radon/radgo/radlib/encoding/cbor"
)

// softKey is a minimal software authenticator.
type softKey struct {
	priv  *ecdsa.PrivateKey
	id    []byte
	count uint32
	flags byte
}

func newSoftKey() *softKey {
	p, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	rand.Read(id)
	return &softKey{priv: p, id: id, flags: FlagUserPresent | FlagUserVerified | FlagBackupEligible}
}

func clientData(typ string, challenge []byte, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": origin, "crossOrigin": false})
	return b
}

func (k *softKey) authData(rpID string, attested bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	ad := append([]byte(nil), h[:]...)
	f := k.flags
	if attested {
		f |= FlagAttestedData
	}
	ad = append(ad, f)
	ad = binary.BigEndian.AppendUint32(ad, k.count)
	if attested {
		ad = append(ad, make([]byte, 16)...)
		ad = binary.BigEndian.AppendUint16(ad, uint16(len(k.id)))
		ad = append(ad, k.id...)
		ck, _ := cose.NewKey(&k.priv.PublicKey, cose.ES256)
		kb, _ := ck.Marshal()
		ad = append(ad, kb...)
	}
	return ad
}

func (k *softKey) create(co *CreationOptions, origin string) []byte {
	cd := clientData("webauthn.create", co.Challenge, origin)
	ao, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(co.RP.ID, true)})
	r := RegistrationResponse{ID: base64.RawURLEncoding.EncodeToString(k.id), RawID: k.id, Type: "public-key"}
	r.Response.ClientDataJSON, r.Response.AttestationObject = cd, ao
	r.Response.Transports = []string{"internal"}
	b, _ := json.Marshal(r)
	return b
}

func (k *softKey) get(ro *RequestOptions, origin string, userHandle []byte) []byte {
	k.count++
	cd := clientData("webauthn.get", ro.Challenge, origin)
	ad := k.authData(ro.RPID, false)
	cdh := sha256.Sum256(cd)
	sig, _ := cose.SignWith(k.priv, cose.ES256, append(append([]byte(nil), ad...), cdh[:]...), cose.ASN1, nil)
	r := AuthenticationResponse{ID: base64.RawURLEncoding.EncodeToString(k.id), RawID: k.id, Type: "public-key"}
	r.Response.ClientDataJSON, r.Response.AuthenticatorData, r.Response.Signature, r.Response.UserHandle = cd, ad, sig, userHandle
	b, _ := json.Marshal(r)
	return b
}

func TestFlow(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Name: "Example", Origins: []string{"https://example.com"}}
	user := User{ID: []byte("user-1"), Name: "alice", DisplayName: "Alice"}
	co, sess, err := rp.BeginRegistration(user, &RegistrationOptions{ResidentKey: "required", UserVerification: UVRequired})
	if err != nil {
		t.Fatal(err)
	}
	// Options and session survive JSON (cookie or session store).
	optsJSON, _ := json.Marshal(co)
	var back map[string]any
	json.Unmarshal(optsJSON, &back)
	if back["challenge"] == nil || back["authenticatorSelection"].(map[string]any)["requireResidentKey"] != true {
		t.Fatalf("%s", optsJSON)
	}
	sj, _ := json.Marshal(sess)
	var sess2 Session
	json.Unmarshal(sj, &sess2)

	key := newSoftKey()
	cred, err := rp.FinishRegistration(&sess2, key.create(co, "https://example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if !cred.BackupEligible || cred.Transports[0] != "internal" || string(cred.UserID) != "user-1" {
		t.Fatalf("%+v", cred)
	}
	// A replayed registration with a new session's challenge fails.
	_, sess3, _ := rp.BeginRegistration(user, nil)
	if _, err := rp.FinishRegistration(sess3, key.create(co, "https://example.com")); err == nil {
		t.Fatal("replayed registration accepted")
	}

	store := map[string]*Credential{string(cred.ID): cred}
	lookup := func(id, uh []byte) (*Credential, error) {
		c, ok := store[string(id)]
		if !ok {
			return nil, errors.New("not found")
		}
		return c, nil
	}
	// Passkey sign-in: no allow list.
	ro, ls, _ := rp.BeginLogin(&LoginOptions{UserVerification: UVRequired})
	upd, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", user.ID), lookup)
	if err != nil || upd.SignCount != 1 {
		t.Fatal(upd, err)
	}
	store[string(cred.ID)] = upd
	// Without a user handle a discoverable sign-in fails.
	ro, ls, _ = rp.BeginLogin(nil)
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", nil), lookup); err == nil {
		t.Fatal("missing user handle accepted")
	}
	// Wrong user handle.
	ro, ls, _ = rp.BeginLogin(nil)
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", []byte("user-2")), lookup); err == nil {
		t.Fatal("foreign user handle accepted")
	}
	// Phishing origin.
	ro, ls, _ = rp.BeginLogin(&LoginOptions{Allow: []Credential{*upd}})
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://examp1e.com", nil), lookup); err == nil {
		t.Fatal("wrong origin accepted")
	}
	// Counter regression.
	ro, ls, _ = rp.BeginLogin(&LoginOptions{Allow: []Credential{*upd}})
	key.count = 0
	if c, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", nil), lookup); !errors.Is(err, ErrPossibleClone) || c == nil {
		t.Fatal(c, err)
	}
	// UV required but not done.
	key.flags &^= FlagUserVerified
	key.count = 10
	ro, ls, _ = rp.BeginLogin(&LoginOptions{UserVerification: UVRequired, Allow: []Credential{*upd}})
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", nil), lookup); err == nil {
		t.Fatal("missing UV accepted")
	}
	// Expired session.
	ro, ls, _ = rp.BeginLogin(&LoginOptions{Allow: []Credential{*upd}})
	ls.Expires = ls.Expires.Add(-rp.timeout() * 2)
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", nil), lookup); err == nil {
		t.Fatal("expired session accepted")
	}
}

func FuzzAuthenticatorData(f *testing.F) {
	k := newSoftKey()
	f.Add(k.authData("example.com", true))
	f.Add(k.authData("example.com", false))
	f.Fuzz(func(t *testing.T, b []byte) {
		ParseAuthenticatorData(b)
	})
}

// A session without a challenge (a zero value, or one decoded from a blob
// that lost it) must never match a response with an empty challenge.
func TestEmptyChallengeSession(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	k := newSoftKey()
	co, s, err := rp.BeginRegistration(User{ID: []byte("u1"), Name: "a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	co.Challenge = nil
	s.Challenge = nil
	if _, err := rp.FinishRegistration(s, k.create(co, "https://example.com")); err == nil {
		t.Fatal("registration verified against a session with no challenge")
	}
}

// register makes a credential for user on rp with a fresh soft key.
func register(t *testing.T, rp *RelyingParty, userID []byte) (*softKey, *Credential) {
	t.Helper()
	co, s, err := rp.BeginRegistration(User{ID: userID, Name: "u"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	k := newSoftKey()
	c, err := rp.FinishRegistration(s, k.create(co, "https://example.com"))
	if err != nil {
		t.Fatal(err)
	}
	return k, c
}

// assertion returns the parts of an authentication response by k.
func (k *softKey) assertion(t *testing.T, ro *RequestOptions) (cd, ad, sig []byte) {
	t.Helper()
	var r AuthenticationResponse
	if err := json.Unmarshal(k.get(ro, "https://example.com", nil), &r); err != nil {
		t.Fatal(err)
	}
	return r.Response.ClientDataJSON, r.Response.AuthenticatorData, r.Response.Signature
}

// A session with no Expires (stored or decoded without "expires") must be
// rejected, not treated as never expiring.
func TestZeroExpiresRejected(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	k, c := register(t, rp, []byte("user-1"))
	ro, s, _ := rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	s.Expires = time.Time{}
	lookup := func(id, uh []byte) (*Credential, error) { return c, nil }
	_, err := rp.FinishLogin(s, k.get(ro, "https://example.com", nil), lookup)
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("FinishLogin with zero Expires: err = %v, want ErrSessionExpired", err)
	}
	co, rs, _ := rp.BeginRegistration(User{ID: []byte("user-2"), Name: "b"}, nil)
	rs.Expires = time.Time{}
	if _, err := rp.FinishRegistration(rs, newSoftKey().create(co, "https://example.com")); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("FinishRegistration with zero Expires: err = %v, want ErrSessionExpired", err)
	}
	// A session that lost "expires" in JSON is rejected too.
	ro, s, _ = rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	var m map[string]any
	sj, _ := json.Marshal(s)
	json.Unmarshal(sj, &m)
	delete(m, "expires")
	sj, _ = json.Marshal(m)
	var s2 Session
	if err := json.Unmarshal(sj, &s2); err != nil || len(s2.AllowCredentials) != 1 {
		t.Fatal(err, string(sj))
	}
	if _, err := rp.FinishLogin(&s2, k.get(ro, "https://example.com", nil), lookup); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("decoded session without expires: err = %v, want ErrSessionExpired", err)
	}
	// An expired session wraps the same sentinel.
	ro, s, _ = rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	s.Expires = rp.now().Add(-time.Second)
	if _, err := rp.FinishLogin(s, k.get(ro, "https://example.com", nil), lookup); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expired session: err = %v, want ErrSessionExpired", err)
	}
}

// VerifyAssertion must reject a credential that is not in the session's
// allow list, as FinishLogin does, even with a valid signature.
func TestVerifyAssertionAllowList(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	_, allowed := register(t, rp, []byte("user-1"))
	other, otherCred := register(t, rp, []byte("user-1"))
	ro, s, _ := rp.BeginLogin(&LoginOptions{Allow: []Credential{*allowed}})
	cd, ad, sig := other.assertion(t, ro)
	if _, err := rp.VerifyAssertion(s, otherCred, cd, ad, sig); !errors.Is(err, ErrUnknownCredential) {
		t.Fatalf("credential outside the allow list: err = %v, want ErrUnknownCredential", err)
	}
	// FinishLogin reports the same sentinel, before calling lookup.
	called := false
	_, err := rp.FinishLogin(s, other.get(ro, "https://example.com", nil), func(id, uh []byte) (*Credential, error) {
		called = true
		return otherCred, nil
	})
	if !errors.Is(err, ErrUnknownCredential) || called {
		t.Fatalf("FinishLogin: err = %v, lookup called = %v", err, called)
	}
	// With an empty allow list (discoverable sign-in) any credential is
	// accepted by VerifyAssertion.
	ro, s, _ = rp.BeginLogin(nil)
	cd, ad, sig = other.assertion(t, ro)
	if _, err := rp.VerifyAssertion(s, otherCred, cd, ad, sig); err != nil {
		t.Fatalf("discoverable VerifyAssertion: %v", err)
	}
}

// VerifyAssertion must reject a credential that belongs to a different
// user than the session's, as FinishLogin does.
func TestVerifyAssertionUserID(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	k, c := register(t, rp, []byte("user-2"))
	ro, s, _ := rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	s.UserID = []byte("user-1")
	cd, ad, sig := k.assertion(t, ro)
	const wrongUser = "webauthn: credential belongs to another user"
	if _, err := rp.VerifyAssertion(s, c, cd, ad, sig); err == nil || err.Error() != wrongUser {
		t.Fatalf("credential of another user: err = %v, want %q", err, wrongUser)
	}
	// FinishLogin reports the same error, once (from VerifyAssertion).
	ro2, s2, _ := rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	s2.UserID = []byte("user-1")
	_, err := rp.FinishLogin(s2, k.get(ro2, "https://example.com", nil), func(id, uh []byte) (*Credential, error) { return c, nil })
	if err == nil || err.Error() != wrongUser {
		t.Fatalf("FinishLogin, credential of another user: err = %v, want %q", err, wrongUser)
	}
	// A session or credential without a user ID skips the check, as in
	// FinishLogin.
	s.UserID = nil
	if _, err := rp.VerifyAssertion(s, c, cd, ad, sig); err != nil {
		t.Fatalf("session without user ID: %v", err)
	}
}

// FinishLogin with a nil session must return an error, not panic.
func TestFinishLoginNilSession(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	k, c := register(t, rp, []byte("user-1"))
	ro, _, _ := rp.BeginLogin(nil)
	lookup := func(id, uh []byte) (*Credential, error) { return c, nil }
	_, err := rp.FinishLogin(nil, k.get(ro, "https://example.com", []byte("user-1")), lookup)
	_, verr := rp.VerifyAssertion(nil, c, nil, nil, nil)
	if err == nil || verr == nil || err.Error() != verr.Error() {
		t.Fatalf("FinishLogin(nil) err = %v, VerifyAssertion(nil) err = %v; want the same error", err, verr)
	}
}

// An empty entry in AllowCredentials must not match a credential with an
// empty ID.
func TestAllowListEmptyID(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
	k, c := register(t, rp, []byte("user-1"))
	ro, s, _ := rp.BeginLogin(&LoginOptions{Allow: []Credential{*c}})
	s.AllowCredentials = []Bytes{{}}
	cd, ad, sig := k.assertion(t, ro)
	empty := *c
	empty.ID = nil
	if _, err := rp.VerifyAssertion(s, &empty, cd, ad, sig); !errors.Is(err, ErrUnknownCredential) {
		t.Fatalf("empty ID against empty allow entry: err = %v, want ErrUnknownCredential", err)
	}
	if err := checkAllowed(s, []byte{}); !errors.Is(err, ErrUnknownCredential) {
		t.Fatalf("checkAllowed(empty): err = %v", err)
	}
}
