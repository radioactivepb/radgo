package ntlm_test

import (
	"encoding/base64"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/ntlm"
)

// The NTLM handshake over HTTP: send Negotiate in an Authorization
// header, parse the server's challenge from WWW-Authenticate, answer with
// Authenticate.
func Example() {
	neg := ntlm.Negotiate()
	fmt.Println("Authorization: NTLM " + base64.StdEncoding.EncodeToString(neg)[:12] + "...")

	// challenge := the decoded "WWW-Authenticate: NTLM ..." value
	// ch, err := ntlm.ParseChallenge(challenge)
	// auth := ntlm.Authenticate(ch, ntlm.Credentials{User: "alice", Domain: "CORP", Password: "..."})

	fmt.Printf("%x\n", ntlm.NTHash("Password"))
	// Output:
	// Authorization: NTLM TlRMTVNTUAAB...
	// a4f49c406510bdcab6824ee7c30fd852
}
