package sasl_test

import (
	"encoding/base64"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
)

// Authenticate to an SMTP server that offers LOGIN and PLAIN, over TLS.
func Example() {
	creds := sasl.Credentials{Username: "alice", Password: "pw"}
	mech := sasl.Choose([]string{"LOGIN", "PLAIN"}, creds, true)
	c, err := sasl.NewClient(mech, creds)
	if err != nil {
		log.Fatal(err)
	}
	name, ir, err := c.Start()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("AUTH", name, base64.StdEncoding.EncodeToString(ir))
	// Output:
	// AUTH PLAIN AGFsaWNlAHB3
}
