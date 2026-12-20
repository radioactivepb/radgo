package keyring

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// memNative is a native keyring in memory, for testing the glue that the
// macOS backend shares.
type memNative struct {
	items map[[2]string]*memItem
	clock int64
}

type memItem struct {
	label  string
	secret []byte
	mod    int64
}

func (m *memNative) set(label, service, account string, secret []byte) error {
	m.clock++
	m.items[[2]string{service, account}] = &memItem{label, append([]byte{}, secret...), m.clock}
	return nil
}

func (m *memNative) search(service, account string, hasService, hasAccount bool) ([]Item, error) {
	var out []Item
	for k, it := range m.items {
		if (hasService && k[0] != service) || (hasAccount && k[1] != account) {
			continue
		}
		out = append(out, Item{Label: it.label, Attributes: map[string]string{"service": k[0], "username": k[1]},
			Modified: time.Unix(it.mod, 0)})
	}
	return out, nil
}

func (m *memNative) secret(service, account string) ([]byte, error) {
	it := m.items[[2]string{service, account}]
	if it == nil {
		return nil, ErrNotFound
	}
	return it.secret, nil
}

func (m *memNative) delete(service, account string) error {
	k := [2]string{service, account}
	if m.items[k] == nil {
		return ErrNotFound
	}
	delete(m.items, k)
	return nil
}

func TestNativeGlue(t *testing.T) {
	ctx := context.Background()
	mem := &memNative{items: map[[2]string]*memItem{}}
	kr := &Keyring{native: mem}
	if !kr.Encrypted() {
		t.Error("native keyring not reported as encrypted")
	}
	if err := kr.SetPassword(ctx, "svc", "ada", "pw1"); err != nil {
		t.Fatal(err)
	}
	if err := kr.SetPassword(ctx, "svc", "bob", "pw2"); err != nil {
		t.Fatal(err)
	}
	if err := kr.SetPassword(ctx, "other", "ada", "pw3"); err != nil {
		t.Fatal(err)
	}
	if pw, err := kr.GetPassword(ctx, "svc", "bob"); pw != "pw2" || err != nil {
		t.Fatalf("GetPassword = %q, %v", pw, err)
	}
	items, err := kr.Search(ctx, map[string]string{"service": "svc"})
	if err != nil || len(items) != 2 {
		t.Fatalf("Search: %v %v", items, err)
	}
	// Get with only "service" takes the newest of the two.
	if got, err := kr.Get(ctx, map[string]string{"service": "svc"}); !bytes.Equal(got, []byte("pw2")) || err != nil {
		t.Fatalf("Get = %q, %v", got, err)
	}
	// Other attributes are refused, not ignored.
	for _, err := range []error{
		kr.Set(ctx, "x", map[string]string{"service": "svc", "username": "ada", "realm": "r"}, nil),
		func() error { _, err := kr.Search(ctx, map[string]string{"zone": "z", "realm": "r"}); return err }(),
		func() error { _, err := kr.Delete(ctx, map[string]string{"realm": "r"}); return err }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "only the attributes") {
			t.Errorf("got %v", err)
		}
	}
	if err := kr.Set(ctx, "x", map[string]string{"username": "ada"}, nil); err == nil {
		t.Error("Set without service allowed")
	}
	if n, err := kr.Delete(ctx, map[string]string{"service": "svc"}); n != 2 || err != nil {
		t.Fatalf("Delete = %d, %v", n, err)
	}
	if _, err := kr.GetPassword(ctx, "svc", "ada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after Delete: %v", err)
	}
	if err := kr.DeletePassword(ctx, "svc", "ada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeletePassword of nothing: %v", err)
	}
	if _, err := kr.Delete(ctx, nil); err == nil {
		t.Error("Delete with no attributes allowed")
	}
	kr.Close()
	if err := kr.SetPassword(ctx, "svc", "ada", "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}
