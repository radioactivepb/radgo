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

	"git.radon.win/radon/radlib-go/intl/locale"
)

// Store is loaded lazily from a gzipped file of lines
// "locale \t key \t value", with \t, \n and \\ escaped in values.
type Store struct {
	gz   []byte
	once sync.Once
	m    map[string]map[string]string
	// longest is the byte length of the longest locale in m.
	longest int
}

// None is stored for a key a locale explicitly does not have (CLDR's
// "∅∅∅"): lookups stop there instead of inheriting from the parent.
const None = "∅∅∅"

// New returns a Store over gzipped data.
func New(gz []byte) *Store { return &Store{gz: gz} }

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

// Fallback returns tag when s has data for it, and DefaultLocale with no
// extensions when Resolve would find only root ("und") data, as
// ECMA-402's ResolveLocale does when no available locale matches (the
// requested -u- keywords are dropped too). ok reports whether tag was
// kept. Constructors call it before Resolve and use the returned tag
// throughout, so that what they report is the locale actually used.
func (s *Store) Fallback(tag locale.Tag) (t locale.Tag, ok bool) {
	if s.Resolve(tag) != "und" {
		return tag, true
	}
	t, err := locale.Parse(DefaultLocale)
	if err != nil {
		panic("cldrdata: " + err.Error())
	}
	return t, false
}

// Resolve picks the best locale the store has for a requested tag:
// lookup on the canonical base name, then on the maximized tag's
// language-script-region, then "und" (constructors avoid that through
// Fallback). A region whose likely script differs from the language's
// (zh-HK, sr-ME) gets that script first, as ICU's locale aliases do.
func (s *Store) Resolve(tag locale.Tag) string {
	s.load()
	c := tag.Canonical()
	if c.Script == "" && c.Region != "" {
		m, err1 := c.Maximize()
		lm, err2 := locale.Tag{Language: c.Language}.Maximize()
		if err1 == nil && err2 == nil && m.Script != lm.Script {
			c.Script = m.Script
		}
	}
	base := s.trim(c.BaseName())
	if l := locale.Lookup([]string{base}, s.Has); l != "" {
		return l
	}
	if m, err := tag.Maximize(); err == nil {
		if l := locale.Lookup([]string{m.Language + "-" + m.Script + "-" + m.Region}, s.Has); l != "" {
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
