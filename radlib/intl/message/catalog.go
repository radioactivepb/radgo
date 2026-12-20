package message

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

// ErrNotFound is returned when no locale of a Printer has the message.
var ErrNotFound = errors.New("message: no such message")

// Catalog holds translated messages: for each locale, a set of keys and the
// patterns for them. Locales are looked up with fallback (fr-CA to fr, then
// the default locale).
type Catalog struct {
	def string

	mu       sync.RWMutex
	messages map[string]map[string]*Message // by locale base name
	fmts     map[string]*Formatter
}

// NewCatalog returns an empty catalog whose last-resort locale is
// defaultLocale (the language the source strings are written in).
func NewCatalog(defaultLocale string) (*Catalog, error) {
	t, err := locale.Parse(defaultLocale)
	if err != nil {
		return nil, err
	}
	return &Catalog{def: t.BaseName(), messages: map[string]map[string]*Message{}, fmts: map[string]*Formatter{}}, nil
}

// Add adds messages for a locale, parsing every pattern; an invalid pattern
// is an error naming its key and nothing from the call is added.
func (c *Catalog) Add(tag string, messages map[string]string) error {
	t, err := locale.Parse(tag)
	if err != nil {
		return err
	}
	parsed := make(map[string]*Message, len(messages))
	keys := make([]string, 0, len(messages))
	for k := range messages {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m, err := Parse(messages[k])
		if err != nil {
			return &addError{prefix: fmt.Sprintf("message: %s: message %q: ", tag, k), err: err}
		}
		parsed[k] = m
	}
	base := t.BaseName()
	c.mu.Lock()
	defer c.mu.Unlock()
	dst := c.messages[base]
	if dst == nil {
		dst = map[string]*Message{}
		c.messages[base] = dst
	}
	for k, m := range parsed {
		dst[k] = m
	}
	return nil
}

// addError is a bad pattern given to Add: its text names the package
// once, then the locale and key, then the parse error without its own
// "message: " prefix. It unwraps to the *SyntaxError.
type addError struct {
	prefix string
	err    error
}

func (e *addError) Error() string {
	return e.prefix + strings.TrimPrefix(e.err.Error(), "message: ")
}

func (e *addError) Unwrap() error { return e.err }

// AddJSON adds a JSON object for a locale. Values are patterns; nested
// objects give dotted keys ({"menu": {"open": "Open"}} adds "menu.open").
func (c *Catalog) AddJSON(tag string, data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("message: %s: %w", tag, err)
	}
	flat := map[string]string{}
	var walk func(prefix string, m map[string]any) error
	walk = func(prefix string, m map[string]any) error {
		for k, v := range m {
			switch x := v.(type) {
			case string:
				flat[prefix+k] = x
			case map[string]any:
				if err := walk(prefix+k+".", x); err != nil {
					return err
				}
			default:
				return fmt.Errorf("message: %s: %s%s is a %T, not a string", tag, prefix, k, v)
			}
		}
		return nil
	}
	if err := walk("", raw); err != nil {
		return err
	}
	return c.Add(tag, flat)
}

// AddFS adds every dir/<locale>.json file of fsys (for example, the files of
// an embed.FS), taking the locale from the file name.
func (c *Catalog) AddFS(fsys fs.FS, dir string) error {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := fs.ReadFile(fsys, path.Join(dir, name))
		if err != nil {
			return err
		}
		if err := c.AddJSON(strings.TrimSuffix(name, ".json"), data); err != nil {
			return err
		}
	}
	return nil
}

// Locales lists the locales that have messages.
func (c *Catalog) Locales() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.messages))
	for l := range c.messages {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Keys lists the message keys of a locale (without fallback).
func (c *Catalog) Keys(tag string) []string {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	for k := range c.messages[t.BaseName()] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Missing lists, sorted, the keys of the default locale that locale tag has
// no message for, directly or by fallback to its parent locales (fr-CA to
// fr): what still needs translating. The default locale itself is not
// counted unless it is tag or one of tag's parents, so Missing of the
// default locale is empty. It returns nil for a tag that does not parse.
func (c *Catalog) Missing(tag string) []string {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	for k := range c.messages[c.def] {
		if m, _ := c.findChain(t.BaseName(), k); m == nil {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Printer returns a Printer that prefers the given locales in order (as from
// an Accept-Language header), falling back to the default locale.
func (c *Catalog) Printer(locales ...string) *Printer { return &Printer{c: c, prefs: locales} }

// Printer formats the catalog's messages for a user's preferred locales.
type Printer struct {
	c     *Catalog
	prefs []string
}

// find returns the message for key and the locale it was found in.
// c.mu must be held.
func (c *Catalog) find(prefs []string, key string) (*Message, string) {
	for _, p := range prefs {
		t, err := locale.Parse(p)
		if err != nil {
			continue
		}
		// Walk this preference's own fallback chain first, so that fr-CA
		// wins over a later preference of de.
		if m, l := c.findChain(t.BaseName(), key); m != nil {
			return m, l
		}
	}
	if m := c.messages[c.def][key]; m != nil {
		return m, c.def
	}
	return nil, ""
}

// findChain returns the message for key from locale base name l or its
// parents, and the locale it was found in; the default locale is used only
// when it is on that chain. c.mu must be held.
func (c *Catalog) findChain(l, key string) (*Message, string) {
	for ; l != "" && l != "und"; l = locale.Parent(l) {
		if m := c.messages[l][key]; m != nil {
			return m, l
		}
	}
	return nil, ""
}

// Format formats the message with the key. Numbers, dates and plural rules
// follow the locale the message was found in. If no locale has the key, the
// result is the key itself and the error is ErrNotFound.
func (p *Printer) Format(key string, args Args) (string, error) {
	p.c.mu.RLock()
	m, l := p.c.find(p.prefs, key)
	p.c.mu.RUnlock()
	if m == nil {
		return key, fmt.Errorf("%w: %q", ErrNotFound, key)
	}
	f, err := p.c.formatter(l)
	if err != nil {
		return key, err
	}
	out, err := f.FormatMessage(m, args)
	if err != nil {
		return key, err
	}
	return out, nil
}

// T formats a message and never fails: a missing key gives the key, and
// missing arguments appear as {name}.
func (p *Printer) T(key string, args Args) string {
	p.c.mu.RLock()
	m, l := p.c.find(p.prefs, key)
	p.c.mu.RUnlock()
	if m == nil {
		return key
	}
	f, err := p.c.lenient(l)
	if err != nil {
		return key
	}
	out, err := f.FormatMessage(m, args)
	if err != nil {
		return key
	}
	return out
}

func (c *Catalog) formatter(tag string) (*Formatter, error) {
	return c.cached(tag, false)
}

func (c *Catalog) lenient(tag string) (*Formatter, error) {
	return c.cached(tag, true)
}

func (c *Catalog) cached(tag string, lenient bool) (*Formatter, error) {
	key := tag
	if lenient {
		key += "\x00lenient"
	}
	c.mu.RLock()
	f := c.fmts[key]
	c.mu.RUnlock()
	if f != nil {
		return f, nil
	}
	f, err := New(tag, Options{Lenient: lenient})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.fmts[key] = f
	c.mu.Unlock()
	return f, nil
}
