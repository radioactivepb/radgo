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

	"git.radon.win/radon/radlib-go/crypto/cose"
	"git.radon.win/radon/radlib-go/encoding/cbor"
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
