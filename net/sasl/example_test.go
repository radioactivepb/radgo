package sasl_test

import (
	"encoding/base64"
	"fmt"

	"git.radon.win/radon/radlib-go/net/sasl"
)

func Example() {
	mech := sasl.Choose([]string{"LOGIN", "PLAIN"}, "", false)
	ir, _ := sasl.Start(mech, sasl.Credentials{User: "alice", Password: "pw"})
	fmt.Println("AUTH", mech, ir)
	b, _ := base64.StdEncoding.DecodeString(ir)
	fmt.Printf("%q\n", b)
	// Output:
	// AUTH PLAIN AGFsaWNlAHB3
	// "\x00alice\x00pw"
}
