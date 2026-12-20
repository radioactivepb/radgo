package webauthn_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"git.radon.win/radon/radgo/radlib/auth/webauthn"
)

// A passkey sign-up and sign-in server. sessions and users stand in for
// your session store and user database.
func Example() {
	rp := &webauthn.RelyingParty{
		ID:      "example.com",
		Name:    "Example",
		Origins: []string{"https://example.com"},
	}
	var pending *webauthn.Session // per browser session in a real app
	creds := map[string]*webauthn.Credential{}

	http.HandleFunc("/register/begin", func(w http.ResponseWriter, r *http.Request) {
		user := webauthn.User{ID: []byte("opaque-user-id"), Name: "alice", DisplayName: "Alice"}
		opts, sess, err := rp.BeginRegistration(user, &webauthn.RegistrationOptions{ResidentKey: "required"})
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		pending = sess
		json.NewEncoder(w).Encode(opts)
	})
	http.HandleFunc("/register/finish", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		cred, err := rp.FinishRegistration(pending, body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		creds[string(cred.ID)] = cred
	})
	http.HandleFunc("/login/begin", func(w http.ResponseWriter, r *http.Request) {
		opts, sess, _ := rp.BeginLogin(nil) // discoverable passkey sign-in
		pending = sess
		json.NewEncoder(w).Encode(opts)
	})
	http.HandleFunc("/login/finish", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		// The request's context bounds the credential lookup (a database
		// query in a real app) and is cancelled if the client goes away.
		cred, err := rp.FinishLoginContext(r.Context(), pending, body, func(ctx context.Context, id, userHandle []byte) (*webauthn.Credential, error) {
			return creds[string(id)], nil
		})
		if err != nil && cred == nil {
			http.Error(w, err.Error(), 401)
			return
		}
		creds[string(cred.ID)] = cred // updated sign count and backup state
		// The user is cred.UserID.
	})
}
