package netrc_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/net/netrc"
)

// Quoted values keep white space, and "account" is an extra password.
func ExampleFind_quoted() {
	data := []byte(`# work machines
machine ftp.example.org login bob password "two words" account dept
`)
	e, ok := netrc.Find(data, "FTP.example.org") // host names match case-insensitively
	fmt.Printf("%q %q %q %v\n", e.Login, e.Password, e.Account, ok)
	// Output: "bob" "two words" "dept" true
}

// Without a matching machine or default entry, ok is false.
func ExampleFind_missing() {
	e, ok := netrc.Find([]byte("machine a.example login x password y\n"), "b.example")
	fmt.Println(e == netrc.Entry{}, ok)
	// Output: true false
}

// Lookup reads a file; here a private temporary one, not the real ~/.netrc.
func ExampleLookup() {
	dir, err := os.MkdirTemp("", "netrc")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "netrc")
	if err := os.WriteFile(path, []byte("machine example.com login alice password s3cret\n"), 0o600); err != nil {
		log.Fatal(err)
	}

	e, ok, err := netrc.Lookup("example.com", &netrc.Options{Path: path})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(e.Login, ok)
	// Output: alice true
}
