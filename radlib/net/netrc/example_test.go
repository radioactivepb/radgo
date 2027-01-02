package netrc_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/netrc"
)

func ExampleFind() {
	data := []byte("machine example.com login alice password s3cret\ndefault login anonymous password guest\n")
	e, ok, err := netrc.Find(data, "example.com")
	fmt.Println(e.Login, e.Password, ok, err)
	e, ok, err = netrc.Find(data, "other.org")
	fmt.Println(e.Login, ok, err)
	// Output:
	// alice s3cret true <nil>
	// anonymous true <nil>
}
