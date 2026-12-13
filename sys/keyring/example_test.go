package keyring_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/keyring"
)

// Store and read a password in the desktop keyring (the Secret Service
// on Linux, the Keychain on macOS).
func Example() {
	ctx := context.Background()
	k, err := keyring.Open(ctx, nil)
	if err != nil {
		fmt.Println("no keyring:", err) // keyring.ErrUnavailable on a headless box
		return
	}
	defer k.Close()

	if err := k.SetPassword(ctx, "example.org", "alice", "s3cret"); err != nil {
		panic(err)
	}
	pw, err := k.GetPassword(ctx, "example.org", "alice")
	fmt.Println(pw, err)
	k.DeletePassword(ctx, "example.org", "alice")
}
