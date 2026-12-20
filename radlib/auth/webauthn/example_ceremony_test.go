package webauthn_test

import (
	"encoding/json"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/auth/webauthn"
)

var rp = &webauthn.RelyingParty{
	ID:      "example.com",
	Name:    "Example",
	Origins: []string{"https://example.com"},
}

// Start a registration: send opts to the browser, keep sess on the server.
func ExampleRelyingParty_BeginRegistration() {
	user := webauthn.User{ID: []byte("opaque-user-id"), Name: "alice", DisplayName: "Alice"}
	opts, sess, err := rp.BeginRegistration(user, &webauthn.RegistrationOptions{ResidentKey: "required"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(opts.RP.ID, opts.User.Name, len(opts.Challenge) > 0, sess.Ceremony)

	// The session is JSON-serializable, for a server-side session store.
	b, _ := json.Marshal(sess)
	var back webauthn.Session
	fmt.Println(json.Unmarshal(b, &back) == nil, back.Ceremony)
	// Output:
	// example.com alice true create
	// true create
}

// A passkey sign-in starts without a user name: no allow list.
func ExampleRelyingParty_BeginLogin() {
	opts, sess, err := rp.BeginLogin(nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sess.Ceremony, len(opts.Challenge) > 0, len(sess.AllowCredentials))
	// Output: get true 0
}

// A response that is not valid JSON is rejected, never trusted.
func ExampleRelyingParty_FinishRegistration() {
	_, sess, err := rp.BeginRegistration(webauthn.User{ID: []byte("u1"), Name: "bob", DisplayName: "Bob"}, nil)
	if err != nil {
		log.Fatal(err)
	}
	_, err = rp.FinishRegistration(sess, []byte("not json"))
	fmt.Println(err != nil)
	// Output: true
}
