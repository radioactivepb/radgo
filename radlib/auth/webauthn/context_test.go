package webauthn

import (
	"context"
	"errors"
	"testing"
)

func TestFinishLoginContext(t *testing.T) {
	rp := &RelyingParty{ID: "example.com", Name: "Example", Origins: []string{"https://example.com"}}
	user := User{ID: []byte("user-1"), Name: "alice", DisplayName: "Alice"}
	co, sess, err := rp.BeginRegistration(user, &RegistrationOptions{ResidentKey: "required"})
	if err != nil {
		t.Fatal(err)
	}
	key := newSoftKey()
	cred, err := rp.FinishRegistration(sess, key.create(co, "https://example.com"))
	if err != nil {
		t.Fatal(err)
	}
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")
	lookup := func(c context.Context, id, uh []byte) (*Credential, error) {
		if c.Value(ctxKey{}) != "v" {
			return nil, errors.New("wrong context")
		}
		return cred, nil
	}
	ro, ls, _ := rp.BeginLogin(nil)
	upd, err := rp.FinishLoginContext(ctx, ls, key.get(ro, "https://example.com", user.ID), lookup)
	if err != nil || upd.SignCount != 1 {
		t.Fatalf("FinishLoginContext: %v", err)
	}
	cred = upd

	// Cancelled before the call: lookup is never reached.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	ro, ls, _ = rp.BeginLogin(nil)
	_, err = rp.FinishLoginContext(cctx, ls, key.get(ro, "https://example.com", user.ID), func(context.Context, []byte, []byte) (*Credential, error) {
		called = true
		return cred, nil
	})
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("cancelled: err = %v, lookup called %v", err, called)
	}

	// Cancelled during lookup: a credential returned late does not
	// complete the login.
	mctx, mcancel := context.WithCancel(context.Background())
	defer mcancel()
	ro, ls, _ = rp.BeginLogin(nil)
	c, err := rp.FinishLoginContext(mctx, ls, key.get(ro, "https://example.com", user.ID), func(context.Context, []byte, []byte) (*Credential, error) {
		mcancel()
		return cred, nil
	})
	if !errors.Is(err, context.Canceled) || c != nil {
		t.Fatalf("cancelled in lookup: cred = %v, err = %v", c, err)
	}

	// A nil lookup is still an error, and FinishLogin still works.
	ro, ls, _ = rp.BeginLogin(nil)
	if _, err := rp.FinishLoginContext(context.Background(), ls, key.get(ro, "https://example.com", user.ID), nil); err == nil {
		t.Fatal("nil lookup accepted")
	}
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", user.ID), nil); err == nil {
		t.Fatal("FinishLogin: nil lookup accepted")
	}
	ro, ls, _ = rp.BeginLogin(nil)
	if _, err := rp.FinishLogin(ls, key.get(ro, "https://example.com", user.ID), func(id, uh []byte) (*Credential, error) { return cred, nil }); err != nil {
		t.Fatalf("FinishLogin: %v", err)
	}
}
