package keyring_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/sys/keyring"
)

// Save, read and delete a password by service and user name.
func ExampleKeyring_SetPassword() {
	ctx := context.Background()
	k, err := keyring.Open(ctx, nil)
	if err != nil {
		log.Print(err)
		return
	}
	defer k.Close()
	if err := k.SetPassword(ctx, "example-app", "alice", "s3cret"); err != nil {
		log.Print(err)
		return
	}
	pw, err := k.GetPassword(ctx, "example-app", "alice")
	fmt.Println(pw, err)
	_ = k.DeletePassword(ctx, "example-app", "alice")
}

// A missing secret is ErrNotFound, not a failure.
func ExampleKeyring_Get() {
	ctx := context.Background()
	k, err := keyring.Open(ctx, nil)
	if err != nil {
		log.Print(err)
		return
	}
	defer k.Close()
	secret, err := k.Get(ctx, map[string]string{"app": "example", "account": "bob"})
	if errors.Is(err, keyring.ErrNotFound) {
		fmt.Println("no token saved yet")
		return
	}
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println(len(secret), "bytes")
}

// Store a secret under your own attributes, then list the matches.
func ExampleKeyring_Search() {
	ctx := context.Background()
	k, err := keyring.Open(ctx, &keyring.Options{RequireEncryption: true})
	if err != nil {
		log.Print(err)
		return
	}
	defer k.Close()
	attrs := map[string]string{"app": "example", "account": "carol"}
	if err := k.Set(ctx, "Example token", attrs, []byte("token")); err != nil {
		log.Print(err)
		return
	}
	items, _ := k.Search(ctx, map[string]string{"app": "example"})
	for _, it := range items {
		fmt.Println(it.Label, it.Attributes["account"])
	}
}
