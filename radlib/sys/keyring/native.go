package keyring

import (
	"fmt"
	"sort"
)

// native is a platform keyring that is not the Secret Service (the macOS
// Keychain, the Windows Credential Manager). openNative, set per platform, returns nil where there is none.
type native interface {
	set(label, service, account string, secret []byte) error
	search(service, account string, hasService, hasAccount bool) ([]Item, error)
	secret(service, account string) ([]byte, error)
	delete(service, account string) error
}

// nativeAttrs maps attributes onto the two that a native keyring has:
// "service" and "username" (the Keychain's service and account). Any other
// attribute is refused, since it could not be stored or matched.
func nativeAttrs(attrs map[string]string) (service, account string, hasService, hasAccount bool, err error) {
	var other []string
	for a, v := range attrs {
		switch a {
		case "service":
			service, hasService = v, true
		case "username":
			account, hasAccount = v, true
		default:
			other = append(other, a)
		}
	}
	if len(other) > 0 {
		sort.Strings(other)
		return "", "", false, false, fmt.Errorf("keyring: this platform's keyring stores only the attributes \"service\" and \"username\", not %q", other)
	}
	return service, account, hasService, hasAccount, nil
}

func (k *Keyring) nativeSet(label string, attrs map[string]string, secret []byte) error {
	service, account, hasService, _, err := nativeAttrs(attrs)
	if err != nil {
		return err
	}
	if !hasService {
		return fmt.Errorf("keyring: this platform's keyring needs a \"service\" attribute")
	}
	return k.native.set(label, service, account, secret)
}

func (k *Keyring) nativeSearch(attrs map[string]string) ([]Item, error) {
	service, account, hasService, hasAccount, err := nativeAttrs(attrs)
	if err != nil {
		return nil, err
	}
	return k.native.search(service, account, hasService, hasAccount)
}

func (k *Keyring) nativeSecret(it Item) ([]byte, error) {
	service, account, _, _, err := nativeAttrs(it.Attributes)
	if err != nil {
		return nil, err
	}
	return k.native.secret(service, account)
}

// nativeDelete deletes item by item, so the count is exact and each delete
// names one (service, account) pair.
func (k *Keyring) nativeDelete(attrs map[string]string) (int, error) {
	items, err := k.nativeSearch(attrs)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		if err := k.native.delete(it.Attributes["service"], it.Attributes["username"]); err != nil {
			if err == ErrNotFound {
				continue // deleted meanwhile
			}
			return n, err
		}
		n++
	}
	return n, nil
}

// nativeOpen reports ErrClosed after Close.
func (k *Keyring) nativeOpen() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.err
}
