package keyring

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

var randReader = rand.Reader

// Item is a stored secret's public part.
type Item struct {
	Path       string // the item's D-Bus object path
	Label      string
	Attributes map[string]string
	Created    time.Time
	Modified   time.Time
	Locked     bool
}

// collection returns the object path of the configured collection,
// creating it (which may prompt) if the alias names none.
func (k *Keyring) collection(ctx context.Context) (string, error) {
	k.mu.Lock()
	p := k.collPath
	k.mu.Unlock()
	if p != "" {
		return p, nil
	}
	vs, err := k.call(ctx, busName, servicePath, ifService, "ReadAlias", "s", k.opts.Collection)
	if err != nil {
		return "", err
	}
	if len(vs) != 1 {
		return "", badReply("ReadAlias")
	}
	p, _ = vs[0].(string)
	if p == "" || p == noPrompt {
		props := map[string]any{ifCollection + ".Label": dbus.Variant{Sig: "s", Value: k.opts.Collection}}
		vs, err := k.call(ctx, busName, servicePath, ifService, "CreateCollection", "a{sv}s", props, k.opts.Collection)
		if err != nil {
			return "", err
		}
		if len(vs) != 2 {
			return "", badReply("CreateCollection")
		}
		p, _ = vs[0].(string)
		if p == "" || p == noPrompt {
			res, err := k.prompt(ctx, str(vs[1]))
			if err != nil {
				return "", err
			}
			p, _ = res.(string)
		}
		if p == "" || p == noPrompt {
			return "", badReply("CreateCollection")
		}
	}
	k.mu.Lock()
	k.collPath = p
	k.mu.Unlock()
	return p, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func attrMap(attrs map[string]string) map[string]any {
	m := make(map[string]any, len(attrs))
	for a, v := range attrs {
		m[a] = v
	}
	return m
}

// unlock unlocks objects, prompting if the service asks to.
func (k *Keyring) unlock(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	vs, err := k.call(ctx, busName, servicePath, ifService, "Unlock", "ao", paths)
	if err != nil {
		return err
	}
	if len(vs) != 2 {
		return badReply("Unlock")
	}
	if _, err := k.prompt(ctx, str(vs[1])); err != nil {
		return err
	}
	return nil
}

// Set stores a secret under attrs in the collection, replacing an item with
// the same attributes.
func (k *Keyring) Set(ctx context.Context, label string, attrs map[string]string, secret []byte) error {
	if k.native != nil {
		if err := k.nativeOpen(); err != nil {
			return err
		}
		return k.nativeSet(label, attrs, secret)
	}
	coll, err := k.collection(ctx)
	if err != nil {
		return err
	}
	s, err := k.encode(secret)
	if err != nil {
		return err
	}
	props := map[string]any{
		ifItem + ".Label":      dbus.Variant{Sig: "s", Value: label},
		ifItem + ".Attributes": dbus.Variant{Sig: "a{ss}", Value: attrMap(attrs)},
	}
	for attempt := 0; ; attempt++ {
		vs, err := k.call(ctx, busName, coll, ifCollection, "CreateItem", "a{sv}(oayays)b", props, s, true)
		var e *Error
		if errors.As(err, &e) && e.Name == "org.freedesktop.Secret.Error.IsLocked" && attempt == 0 {
			if err := k.unlock(ctx, []string{coll}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if len(vs) != 2 {
			return badReply("CreateItem")
		}
		if item := str(vs[0]); item == "" || item == noPrompt {
			if _, err := k.prompt(ctx, str(vs[1])); err != nil {
				return err
			}
		}
		return nil
	}
}

// encode makes the (oayays) secret struct.
func (k *Keyring) encode(secret []byte) ([]any, error) {
	if k.key == nil {
		return []any{k.session, []byte{}, append([]byte{}, secret...), contentType(secret)}, nil
	}
	iv, ct, err := encrypt(k.key, secret)
	if err != nil {
		return nil, err
	}
	return []any{k.session, iv, ct, contentType(secret)}, nil
}

// contentType is the Secret Service content type for secret: "text/plain"
// (what libsecret sends for passwords) when it is valid UTF-8, otherwise
// "application/octet-stream". KWallet rejects non-UTF-8 bytes declared as
// text; GNOME Keyring accepts both.
func contentType(secret []byte) string {
	if utf8.Valid(secret) {
		return "text/plain"
	}
	return "application/octet-stream"
}

// decode reads a (oayays) secret struct.
func (k *Keyring) decode(v any) ([]byte, error) {
	st, ok := v.([]any)
	if !ok || len(st) != 4 {
		return nil, badReply("GetSecrets")
	}
	params, ok1 := st[1].([]byte)
	value, ok2 := st[2].([]byte)
	if !ok1 || !ok2 {
		return nil, badReply("GetSecrets")
	}
	if str(st[0]) != k.session {
		return nil, fmt.Errorf("keyring: secret is for another session")
	}
	if k.key == nil {
		return append([]byte{}, value...), nil
	}
	return decrypt(k.key, params, value)
}

// search finds the items with attrs in the collection.
func (k *Keyring) search(ctx context.Context, attrs map[string]string) ([]string, error) {
	coll, err := k.collection(ctx)
	if err != nil {
		return nil, err
	}
	vs, err := k.call(ctx, busName, coll, ifCollection, "SearchItems", "a{ss}", attrMap(attrs))
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, badReply("SearchItems")
	}
	paths, ok := vs[0].([]string)
	if !ok {
		return nil, badReply("SearchItems")
	}
	sort.Strings(paths)
	return paths, nil
}

// Get returns the secret of the first item with attrs, unlocking it if
// needed. When several items match, the most recently modified wins.
func (k *Keyring) Get(ctx context.Context, attrs map[string]string) ([]byte, error) {
	items, err := k.Search(ctx, attrs)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Modified.After(items[j].Modified) })
	return k.Secret(ctx, items[0])
}

// Secret returns an item's secret, unlocking the item if needed.
func (k *Keyring) Secret(ctx context.Context, it Item) ([]byte, error) {
	if k.native != nil {
		if err := k.nativeOpen(); err != nil {
			return nil, err
		}
		return k.nativeSecret(it)
	}
	if it.Locked {
		if err := k.unlock(ctx, []string{it.Path}); err != nil {
			return nil, err
		}
	}
	vs, err := k.call(ctx, busName, it.Path, ifItem, "GetSecret", "o", k.session)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Name == "org.freedesktop.Secret.Error.IsLocked" && !it.Locked {
			it.Locked = true
			return k.Secret(ctx, it)
		}
		return nil, err
	}
	if len(vs) != 1 {
		return nil, badReply("GetSecret")
	}
	return k.decode(vs[0])
}

// Search lists the items with attrs (all items for an empty map).
func (k *Keyring) Search(ctx context.Context, attrs map[string]string) ([]Item, error) {
	if k.native != nil {
		if err := k.nativeOpen(); err != nil {
			return nil, err
		}
		return k.nativeSearch(attrs)
	}
	paths, err := k.search(ctx, attrs)
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(paths))
	for _, p := range paths {
		it, err := k.item(ctx, p)
		if err != nil {
			var e *Error
			if errors.As(err, &e) && e.Name == "org.freedesktop.Secret.Error.NoSuchObject" {
				continue // deleted meanwhile
			}
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

func (k *Keyring) item(ctx context.Context, path string) (Item, error) {
	vs, err := k.call(ctx, busName, path, ifProps, "GetAll", "s", ifItem)
	if err != nil {
		return Item{}, err
	}
	if len(vs) != 1 {
		return Item{}, badReply("GetAll")
	}
	props, ok := vs[0].(map[string]any)
	if !ok {
		return Item{}, badReply("GetAll")
	}
	it := Item{Path: path, Label: str(props["Label"]), Attributes: map[string]string{}}
	if am, ok := props["Attributes"].(map[string]any); ok {
		for a, v := range am {
			it.Attributes[a] = str(v)
		}
	}
	if t, ok := props["Created"].(uint64); ok && t < 1<<40 {
		it.Created = time.Unix(int64(t), 0)
	}
	if t, ok := props["Modified"].(uint64); ok && t < 1<<40 {
		it.Modified = time.Unix(int64(t), 0)
	}
	it.Locked, _ = props["Locked"].(bool)
	return it, nil
}

// Delete removes every item with attrs and returns how many it removed.
// An empty attrs map is refused rather than deleting the whole collection.
func (k *Keyring) Delete(ctx context.Context, attrs map[string]string) (int, error) {
	if len(attrs) == 0 {
		return 0, errors.New("keyring: Delete needs at least one attribute")
	}
	if k.native != nil {
		if err := k.nativeOpen(); err != nil {
			return 0, err
		}
		return k.nativeDelete(attrs)
	}
	paths, err := k.search(ctx, attrs)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range paths {
		vs, err := k.call(ctx, busName, p, ifItem, "Delete", "")
		var e *Error
		if errors.As(err, &e) && e.Name == "org.freedesktop.Secret.Error.IsLocked" {
			if err := k.unlock(ctx, []string{p}); err != nil {
				return n, err
			}
			vs, err = k.call(ctx, busName, p, ifItem, "Delete", "")
		}
		if err != nil {
			return n, err
		}
		if len(vs) == 1 {
			if _, err := k.prompt(ctx, str(vs[0])); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}

// SetPassword stores a password for a service and user name.
func (k *Keyring) SetPassword(ctx context.Context, service, user, password string) error {
	return k.Set(ctx, "Password for '"+user+"' on '"+service+"'",
		map[string]string{"service": service, "username": user}, []byte(password))
}

// GetPassword returns the password stored for a service and user name.
func (k *Keyring) GetPassword(ctx context.Context, service, user string) (string, error) {
	b, err := k.Get(ctx, map[string]string{"service": service, "username": user})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// DeletePassword removes the password for a service and user name.
func (k *Keyring) DeletePassword(ctx context.Context, service, user string) error {
	n, err := k.Delete(ctx, map[string]string{"service": service, "username": user})
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}
