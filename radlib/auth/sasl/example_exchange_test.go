package sasl_test

import (
	"errors"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
)

// LOGIN has no initial response: the server asks for each value.
func ExampleNewClient_login() {
	c, err := sasl.NewClient(sasl.Login, sasl.Credentials{Username: "alice", Password: "pw"})
	if err != nil {
		log.Fatal(err)
	}
	mech, ir, _ := c.Start()
	fmt.Println(mech, len(ir))
	user, _ := c.Next([]byte("Username:"))
	pass, _ := c.Next([]byte("Password:"))
	fmt.Println(string(user), string(pass))
	// Output:
	// LOGIN 0
	// alice pw
}

// XOAUTH2 sends a bearer token, as Gmail and Outlook expect.
func ExampleNewClient_xoauth2() {
	c, err := sasl.NewClient(sasl.XOAuth2, sasl.Credentials{Username: "alice@example.com", Token: "tok"})
	if err != nil {
		log.Fatal(err)
	}
	mech, ir, _ := c.Start()
	fmt.Printf("%s %q\n", mech, ir)
	// Output: XOAUTH2 "user=alice@example.com\x01auth=Bearer tok\x01\x01"
}

// Check errors with errors.Is.
func ExampleNewClient_errors() {
	_, err := sasl.NewClient("SCRAM-SHA-256", sasl.Credentials{Username: "a", Password: "b"})
	fmt.Println(errors.Is(err, sasl.ErrUnsupported))

	_, err = sasl.NewClient(sasl.XOAuth2, sasl.Credentials{Username: "a"}) // no token
	fmt.Println(errors.Is(err, sasl.ErrInvalidCredentials))

	fmt.Printf("%q\n", sasl.Choose([]string{"GSSAPI"}, sasl.Credentials{Username: "a"}, true))
	// Without TLS, PLAIN would send the password in the clear.
	fmt.Printf("%q\n", sasl.Choose([]string{"PLAIN"}, sasl.Credentials{Username: "a", Password: "b"}, false))
	// Output:
	// true
	// true
	// ""
	// ""
}
