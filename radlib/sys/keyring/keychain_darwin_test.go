package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestCFRoundTrip checks the CoreFoundation glue without touching any
// keychain.
func TestCFRoundTrip(t *testing.T) {
	if err := loadCF(); err != nil {
		t.Fatal(err)
	}
	var o cfObjects
	defer o.release()
	for _, s := range []string{"", "a", "héllo wörld", "日本語", "emoji \U0001F600", string(bytes.Repeat([]byte("x"), 5000))} {
		ref, err := o.str(s)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := goString(ref); !ok || got != s {
			t.Errorf("string %.20q: got %.20q %v", s, got, ok)
		}
		if _, ok := goBytes(ref); ok {
			t.Error("a CFString read as CFData")
		}
	}
	for _, b := range [][]byte{nil, {0}, {0, 1, 2, 0xff}, bytes.Repeat([]byte{7}, 70000)} {
		ref, err := o.data(b)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := goBytes(ref); !ok || !bytes.Equal(got, b) {
			t.Errorf("data of %d bytes: got %d %v", len(b), len(got), ok)
		}
	}
	d, err := o.dict()
	if err != nil {
		t.Fatal(err)
	}
	k, _ := o.str("key")
	v, _ := o.str("value")
	set(d, k, v)
	if got, _ := goString(ffiDictGet(d, k)); got != "value" {
		t.Errorf("dictionary value %q", got)
	}
	if typeOf(cf.booleanTrue) == cf.stringID || cf.kSecClassGenericPassword == 0 {
		t.Error("constants not loaded")
	}
	if s, ok := goString(cf.kSecClassGenericPassword); !ok || s != "genp" {
		t.Errorf("kSecClassGenericPassword = %q", s)
	}
	if err := secError(errSecDuplicateItem); err == nil || err.(*Error).Message == "" {
		t.Errorf("error message: %v", err)
	}
}

// TestKeychain writes to the login keychain, so it runs only with
// KEYRING_TEST_KEYCHAIN=1. Items use a unique service name and are deleted.
func TestKeychain(t *testing.T) {
	if os.Getenv("KEYRING_TEST_KEYCHAIN") != "1" {
		t.Skip("set KEYRING_TEST_KEYCHAIN=1 to write to the login keychain")
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(time.Minute, 4*time.Minute))
	defer cancel()
	kr, err := Open(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer kr.Close()
	if kr.native == nil {
		t.Fatal("Open did not use the Keychain")
	}
	svc := fmt.Sprintf("radlib-keyring-test-%d", time.Now().UnixNano())
	defer kr.Delete(context.Background(), map[string]string{"service": svc})
	for n := 0; n <= 40; n++ {
		secret := bytes.Repeat([]byte{byte(n), 0, 0xff}, n)[:n]
		user := fmt.Sprint("user", n)
		if err := kr.Set(ctx, "test "+user, map[string]string{"service": svc, "username": user}, secret); err != nil {
			t.Fatalf("Set %d: %v", n, err)
		}
		got, err := kr.Get(ctx, map[string]string{"service": svc, "username": user})
		if err != nil || !bytes.Equal(got, secret) {
			t.Fatalf("Get %d: %x %v", n, got, err)
		}
	}
	items, err := kr.Search(ctx, map[string]string{"service": svc})
	if err != nil || len(items) != 41 {
		t.Fatalf("Search: %d items, %v", len(items), err)
	}
	if it := items[0]; it.Label == "" || it.Created.IsZero() || it.Modified.IsZero() || time.Since(it.Created) > time.Hour {
		t.Errorf("item %+v", it)
	}
	// Replacing keeps one item and updates the secret.
	if err := kr.SetPassword(ctx, svc, "user1", "replaced"); err != nil {
		t.Fatal(err)
	}
	if pw, err := kr.GetPassword(ctx, svc, "user1"); pw != "replaced" || err != nil {
		t.Fatalf("after replace: %q %v", pw, err)
	}
	if items, _ := kr.Search(ctx, map[string]string{"service": svc, "username": "user1"}); len(items) != 1 {
		t.Fatalf("replace left %d items", len(items))
	}
	if n, err := kr.Delete(ctx, map[string]string{"service": svc}); n != 41 || err != nil {
		t.Fatalf("Delete = %d, %v", n, err)
	}
	if _, err := kr.GetPassword(ctx, svc, "user1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after Delete: %v", err)
	}
}
