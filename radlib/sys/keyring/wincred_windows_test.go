//go:build windows

package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// openWincred opens the Credential Manager, skipping where the session
// has no credential store (service sessions on some CI runners).
func openWincred(t *testing.T) (*Keyring, string) {
	t.Helper()
	k, err := Open(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { k.Close() })
	service := fmt.Sprintf("radlib-keyring-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	if _, err := k.Search(context.Background(), map[string]string{"service": service}); errors.Is(err, ErrUnavailable) {
		t.Skip("no credential store in this session:", err)
	}
	t.Cleanup(func() { k.Delete(context.Background(), map[string]string{"service": service}) })
	return k, service
}

// TestWincredRoundTrip stores, finds, reads, replaces and deletes secrets
// in the real Credential Manager under a unique service name.
func TestWincredRoundTrip(t *testing.T) {
	k, service := openWincred(t)
	ctx := context.Background()
	if !k.Encrypted() {
		t.Error("Encrypted() = false for the Credential Manager")
	}
	if err := k.SetPassword(ctx, service, "ada", "hunter2"); err != nil {
		t.Fatal(err)
	}
	if err := k.Set(ctx, "Bob's key", map[string]string{"service": service, "username": "bo:b"}, []byte{0, 1, 2, 0xff}); err != nil {
		t.Fatal(err)
	}
	pw, err := k.GetPassword(ctx, service, "ada")
	if err != nil || pw != "hunter2" {
		t.Fatalf("GetPassword = %q, %v", pw, err)
	}
	b, err := k.Get(ctx, map[string]string{"service": service, "username": "bo:b"})
	if err != nil || !bytes.Equal(b, []byte{0, 1, 2, 0xff}) {
		t.Fatalf("Get = %x, %v", b, err)
	}
	items, err := k.Search(ctx, map[string]string{"service": service})
	if err != nil || len(items) != 2 {
		t.Fatalf("Search = %v, %v; want 2 items", items, err)
	}
	for _, it := range items {
		if it.Attributes["service"] != service {
			t.Errorf("item service %q", it.Attributes["service"])
		}
		if it.Attributes["username"] == "bo:b" && it.Label != "Bob's key" {
			t.Errorf("label %q", it.Label)
		}
		if it.Modified.IsZero() || time.Since(it.Modified) > time.Hour {
			t.Errorf("Modified = %v", it.Modified)
		}
	}
	items, err = k.Search(ctx, map[string]string{"username": "bo:b", "service": service})
	if err != nil || len(items) != 1 {
		t.Fatalf("Search by both = %v, %v", items, err)
	}
	if err := k.SetPassword(ctx, service, "ada", "new"); err != nil {
		t.Fatal(err)
	}
	if pw, _ := k.GetPassword(ctx, service, "ada"); pw != "new" {
		t.Errorf("after replace: %q", pw)
	}
	// Service+":bo" with user "b" has the same target as "bo:b": it must
	// not replace Bob's key.
	if err := k.SetPassword(ctx, service+":bo", "b", "x"); err == nil {
		t.Error("Set replaced a credential of another user name")
	}
	if b, err := k.Get(ctx, map[string]string{"service": service, "username": "bo:b"}); err != nil || len(b) != 4 {
		t.Errorf("Bob's key after the refused Set: %v, %v", b, err)
	}
	if err := k.DeletePassword(ctx, service, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.GetPassword(ctx, service, "ada"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v, want ErrNotFound", err)
	}
	n, err := k.Delete(ctx, map[string]string{"service": service})
	if err != nil || n != 1 {
		t.Errorf("Delete = %d, %v; want 1", n, err)
	}
}

func TestWincredLimits(t *testing.T) {
	k, service := openWincred(t)
	ctx := context.Background()
	if err := k.Set(ctx, "", map[string]string{"service": service, "username": "big"}, make([]byte, maxCredBlob+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Set of %d bytes: %v, want ErrTooLarge", maxCredBlob+1, err)
	}
	if err := k.Set(ctx, strings.Repeat("L", 400), map[string]string{"service": service, "username": "max"}, make([]byte, maxCredBlob)); err != nil {
		t.Fatalf("Set of %d bytes: %v", maxCredBlob, err)
	}
	items, err := k.Search(ctx, map[string]string{"service": service, "username": "max"})
	if err != nil || len(items) != 1 || len(items[0].Label) != maxCredComment {
		t.Fatalf("Search = %v, %v; want one item with a %d-unit label", items, err, maxCredComment)
	}
	if _, err := k.Get(ctx, map[string]string{"service": service, "username": "nobody"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v, want ErrNotFound", err)
	}
	if err := k.Set(ctx, "", map[string]string{"service": service, "other": "x"}, nil); err == nil {
		t.Error("an attribute other than service and username was accepted")
	}
}
