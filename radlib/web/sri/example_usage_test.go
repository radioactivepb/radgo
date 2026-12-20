package sri_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/web/sri"
)

// ExampleVerifier checks a body that arrives in pieces.
func ExampleVerifier() {
	body := []byte("alert('Hello, world.');")
	integrity := sri.Sum(sri.SHA256, body)

	v := sri.NewVerifier(integrity)
	v.Write(body[:10])
	v.Write(body[10:])
	fmt.Println(v.Verify())

	v = sri.NewVerifier(integrity)
	v.Write([]byte("alert('Hacked.');"))
	fmt.Println(v.Verify())
	// Output:
	// <nil>
	// sri: integrity mismatch
}
