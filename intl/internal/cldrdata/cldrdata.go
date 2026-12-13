// Package cldrdata stores per-locale CLDR values as flat key paths, each
// locale holding only what differs from its parent, and resolves lookups
// along the CLDR parent chain.
package cldrdata

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

// Store is loaded lazily from a gzipped file of lines
// "locale \t key \t value", with \t, \n and \\ escaped in values.
type Store struct {
	gz []byte
	// gated is set by NewService: Resolve picks only locales in icu,
	// the locales V8 makes available to svc.
	gated bool
	svc   Service
	icu   map[string]bool
	once  sync.Once
	m     map[string]map[string]string
	// longest is the byte length of the longest locale in m.
	longest int
}

// None is stored for a key a locale explicitly does not have (CLDR's
// "∅∅∅"): lookups stop there instead of inheriting from the parent.
const None = "∅∅∅"

// New returns a Store over gzipped data. Resolve may pick any locale in
// it; stores whose constructors resolve locales use NewService instead.
func New(gz []byte) *Store { return &Store{gz: gz} }

// NewService returns a Store over gzipped data whose Resolve picks only
// locales that V8 makes available to the service svc (see Service), so
// that a locale ICU does not ship, or one without the service's ICU data,
// falls back as it does in Intl.
func NewService(gz []byte, svc Service) *Store {
	return &Store{gz: gz, gated: true, svc: svc}
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (s *Store) load() {
	s.once.Do(func() {
		s.m = map[string]map[string]string{}
		zr, err := gzip.NewReader(bytes.NewReader(s.gz))
		if err != nil {
			panic("cldrdata: " + err.Error())
		}
		sc := bufio.NewScanner(zr)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line := sc.Text()
			loc, rest, ok := strings.Cut(line, "\t")
			if !ok {
				continue
			}
			key, val, _ := strings.Cut(rest, "\t")
			m := s.m[loc]
			if m == nil {
				m = map[string]string{}
				s.m[loc] = m
				s.longest = max(s.longest, len(loc))
			}
			m[key] = unescape(val)
		}
		if s.gated {
			s.icu = icuLocales(s.svc)
		}
	})
}

// Has reports whether the store has an entry for exactly this locale.
func (s *Store) Has(loc string) bool {
	s.load()
	_, ok := s.m[loc]
	return ok
}

// Locales returns every locale in the store.
func (s *Store) Locales() []string {
	s.load()
	out := make([]string, 0, len(s.m))
	for l := range s.m {
		out = append(out, l)
	}
	return out
}

// Get resolves key for loc through the parent chain, ending at "und".
func (s *Store) Get(loc, key string) (string, bool) {
	s.load()
	for l := loc; l != ""; l = locale.Parent(l) {
		if v, ok := s.m[l][key]; ok {
			if v == None {
				return "", false
			}
			return v, true
		}
	}
	return "", false
}

// Prefix returns every key under prefix (resolved through the parent
// chain, nearest locale winning), with the prefix removed.
func (s *Store) Prefix(loc, prefix string) map[string]string {
	s.load()
	out := map[string]string{}
	for l := loc; l != ""; l = locale.Parent(l) {
		for k, v := range s.m[l] {
			if strings.HasPrefix(k, prefix) {
				if _, ok := out[k[len(prefix):]]; !ok {
					out[k[len(prefix):]] = v
				}
			}
		}
	}
	for k, v := range out {
		if v == None {
			delete(out, k)
		}
	}
	return out
}

// Local returns the keys under prefix that this exact locale holds
// (not inherited), with the prefix removed. None entries are included.
func (s *Store) Local(loc, prefix string) map[string]string {
	s.load()
	out := map[string]string{}
	for k, v := range s.m[loc] {
		if strings.HasPrefix(k, prefix) {
			out[k[len(prefix):]] = v
		}
	}
	return out
}

// DefaultLocale is the locale used for a requested locale the data has
// nothing for, as ECMA-402's DefaultLocale (en-US in Node with no locale
// set). intl/collate and intl/displaynames use the same default.
const DefaultLocale = "en-US"

// defaultTag is DefaultLocale parsed once.
var defaultTag = func() locale.Tag {
	t, err := locale.Parse(DefaultLocale)
	if err != nil {
		panic("cldrdata: " + err.Error())
	}
	return t
}()

// Fallback returns tag when Resolve finds a locale for it, and
// DefaultLocale with no extensions when Resolve finds none ("und"), as
// ECMA-402's ResolveLocale does when no available locale matches (the
// requested -u- keywords are dropped too). ok reports whether tag was
// kept. Constructors call it before Resolve and use the returned tag
// throughout, so that what they report is the locale actually used.
func (s *Store) Fallback(tag locale.Tag) (t locale.Tag, ok bool) {
	if s.Resolve(tag) != "und" {
		return tag, true
	}
	return defaultTag, false
}

// available reports whether Resolve may pick loc: the store has it and,
// for a store made with NewService, V8 counts it as available to the
// service.
func (s *Store) available(loc string) bool {
	if !s.Has(loc) {
		return false
	}
	return !s.gated || s.icu[loc]
}

// Resolve picks the best locale the store has for a requested tag:
// lookup on the canonical base name, then on the maximized tag's
// language-script-region, then "und" (constructors avoid that through
// Fallback). A tag whose language is "und" gets "und" when the lookup
// fails, not its maximized locale: Intl gives en-US for und-FR, not fr.
// For a store made with NewService, only locales available to the service
// count. A region whose likely script differs from the language's
// (zh-HK, sr-ME) gets that script first, as ICU's locale aliases do.
func (s *Store) Resolve(tag locale.Tag) string {
	s.load()
	return s.resolve(tag, s.available)
}

// ResolveAny is Resolve without the service's own availability: any
// locale in the store that ICU ships counts (AnyService), whether or not
// its bundle has the service's resource. It is ICU's own data lookup for
// the locale an Intl service resolved, which falls back to root rather
// than to DefaultLocale (see intl/internal/icuhook). CLDR locales ICU
// does not ship never count: V8 hands ICU the resolved locale, ku for
// ku-Arab, so ICU never sees them.
func (s *Store) ResolveAny(tag locale.Tag) string {
	s.load()
	icu := icuLocales(AnyService)
	return s.resolve(tag, func(l string) bool { return s.Has(l) && icu[l] })
}

func (s *Store) resolve(tag locale.Tag, available func(string) bool) string {
	c := tag.Canonical()
	if c.Script == "" && c.Region != "" {
		m, err1 := c.Maximize()
		lm, err2 := locale.Tag{Language: c.Language}.Maximize()
		if err1 == nil && err2 == nil && m.Script != lm.Script {
			c.Script = m.Script
		}
	}
	base := s.trim(c.BaseName())
	if l := locale.Lookup([]string{base}, available); l != "" {
		return l
	}
	if c.Language == "und" {
		return "und"
	}
	if m, err := tag.Maximize(); err == nil {
		if l := locale.Lookup([]string{m.Language + "-" + m.Script + "-" + m.Region}, available); l != "" {
			return l
		}
	}
	return "und"
}

// trim drops trailing subtags of a base name longer than any locale in
// the store, which Lookup would otherwise try (and hash) one by one: a
// tag with thousands of variants made Resolve quadratic.
func (s *Store) trim(base string) string {
	for len(base) > s.longest {
		i := strings.LastIndexByte(base, '-')
		if i < 0 {
			break
		}
		base = base[:i]
	}
	return base
}
