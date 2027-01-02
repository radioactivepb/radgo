// Package cldrdata stores per-locale CLDR values as flat key paths, each
// locale holding only what differs from its parent, and resolves lookups
// along the CLDR parent chain.
package cldrdata

import (
	"bytes"
	"cmp"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// Store is loaded lazily from a gzipped file of lines
// "locale \t key \t value", with \t, \n and \\ escaped in values, all
// lines of a locale together. Pack makes such a file of several gzip
// members, each with the lines of a few languages, and an index of them, so
// that a program unpacks only the languages it asks for: all of them take
// tens of milliseconds and megabytes.
type Store struct {
	// gz points to the variable with the file, so that the compiler makes
	// the Store and nothing at the program's start refers to the file: the
	// linker leaves out one that the program can't ask for.
	gz *[]byte
	// gated is set by NewService: Resolve picks only locales in icu,
	// the locales V8 makes available to svc.
	gated bool
	svc   Service
	icu   map[string]bool
	once  sync.Once
	m     map[string]*values
	// longest is the byte length of the longest locale in m.
	longest int
}

// member is one member of a Store's gzip file.
type member struct {
	gz   []byte
	once sync.Once
	text map[string]string // the lines of each locale
}

// values are what one locale holds.
type values struct {
	loc  string
	in   *member
	once sync.Once
	m    map[string]string
}

// get returns the values by key, reading them the first time. v may be nil,
// for a locale that the Store doesn't have.
func (v *values) get() map[string]string {
	if v == nil {
		return nil
	}
	v.once.Do(func() {
		v.in.unpack()
		text := v.in.text[v.loc]
		v.m = make(map[string]string, strings.Count(text, "\n"))
		for line := range strings.Lines(text) {
			_, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
			key, val, _ := strings.Cut(rest, "\t")
			v.m[key] = unescape(val)
		}
	})
	return v.m
}

// unpack reads the member the first time. It ends the program where the
// file, which is part of it, is damaged.
func (m *member) unpack() {
	m.once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(m.gz))
		if err != nil {
			panic("cldrdata: " + err.Error())
		}
		var b strings.Builder
		b.Grow(int(binary.LittleEndian.Uint32(m.gz[len(m.gz)-4:]))) // gzip's ISIZE
		if _, err := io.Copy(&b, zr); err != nil {
			panic("cldrdata: " + err.Error())
		}
		m.text = map[string]string{}
		for s := b.String(); s != ""; {
			loc, _, ok := strings.Cut(s, "\t")
			if !ok {
				break
			}
			n := 0
			for strings.HasPrefix(s[n:], loc) && strings.HasPrefix(s[n+len(loc):], "\t") {
				i := strings.IndexByte(s[n:], '\n')
				if i < 0 {
					n = len(s)
					break
				}
				n += i + 1
			}
			m.text[loc], s = s[:n], s[n:]
		}
	})
}

// None is stored for a key a locale explicitly does not have (CLDR's
// "∅∅∅"): lookups stop there instead of inheriting from the parent.
const None = "∅∅∅"

// New returns a Store over the gzipped data in a variable. Resolve may pick any locale in
// it; stores whose constructors resolve locales use NewService instead.
func New(gz *[]byte) *Store { return &Store{gz: gz} }

// NewService returns a Store over gzipped data whose Resolve picks only
// locales that V8 makes available to the service svc (see Service), so
// that a locale ICU does not ship, or one without the service's ICU data,
// falls back as it does in Intl.
func NewService(gz *[]byte, svc Service) *Store {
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

// indexID marks the index in the gzip header's extra field.
const indexID = "RL"

// index splits a file of Pack into its members, each with its locales. ok
// is false for any other gzip file.
func index(gz []byte) (members []*member, locs [][]string, ok bool) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		panic("cldrdata: " + err.Error())
	}
	x := zr.Header.Extra
	if len(x) < 4 || string(x[:2]) != indexID {
		return nil, nil, false
	}
	text, err := io.ReadAll(flate.NewReader(bytes.NewReader(x[4:])))
	if err != nil {
		panic("cldrdata: " + err.Error())
	}
	var sizes []int
	total := 0
	for line := range strings.Lines(string(text)) {
		f := strings.Fields(line)
		n, err := strconv.Atoi(f[0])
		if err != nil {
			panic("cldrdata: " + err.Error())
		}
		sizes, locs = append(sizes, n), append(locs, f[1:])
		total += n
	}
	rest := gz[len(gz)-total:] // after the empty member with the index
	for _, n := range sizes {
		members = append(members, &member{gz: rest[:n:n]})
		rest = rest[n:]
	}
	return members, locs, true
}

func (s *Store) load() {
	s.once.Do(func() {
		s.m = map[string]*values{}
		members, locs, ok := index(*s.gz)
		if !ok {
			all := &member{gz: *s.gz}
			all.unpack()
			members, locs = []*member{all}, [][]string{slices.Collect(maps.Keys(all.text))}
		}
		for i, m := range members {
			for _, l := range locs[i] {
				s.m[l] = &values{loc: l, in: m}
				s.longest = max(s.longest, len(l))
			}
		}
		if s.gated {
			s.icu = icuLocales(s.svc)
		}
	})
}

// packSize is the least text that Pack puts into a member, but for the
// last. Smaller members would hardly be read faster, and take more room.
const packSize = 32 << 10

// Pack compresses lines, those of each locale together and of each
// language too, into a file for New. It is a gzip file of the same lines
// for any other program, such as zcat.
func Pack(lines string) ([]byte, error) {
	var body, idx bytes.Buffer
	member := func(w io.Writer, extra []byte, text string) error {
		zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
		if err != nil {
			return err
		}
		zw.Header.Extra = extra
		return cmp.Or(second(io.WriteString(zw, text)), zw.Close())
	}
	flush := func(text string, locs []string) error {
		before := body.Len()
		err := member(&body, nil, text)
		idx.WriteString(strconv.Itoa(body.Len()-before) + " " + strings.Join(locs, " ") + "\n")
		return err
	}
	var locs []string
	start, at := 0, 0
	lang, loc := "", ""
	for line := range strings.Lines(lines) {
		l, _, _ := strings.Cut(line, "\t")
		if l != loc {
			next, _, _ := strings.Cut(l, "-")
			if next != lang && at-start >= packSize {
				if err := flush(lines[start:at], locs); err != nil {
					return nil, err
				}
				start, locs = at, nil
			}
			lang, loc, locs = next, l, append(locs, l)
		}
		at += len(line)
	}
	if err := flush(lines[start:], locs); err != nil {
		return nil, err
	}
	if start == 0 {
		return body.Bytes(), nil // one member needs no index
	}
	var z bytes.Buffer
	z.WriteString(indexID + "\x00\x00")
	fw, err := flate.NewWriter(&z, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if err := cmp.Or(second(fw.Write(idx.Bytes())), fw.Close()); err != nil {
		return nil, err
	}
	x := z.Bytes()
	if len(x) > 0xffff {
		return nil, errors.New("cldrdata: the index is too long for gzip's extra field")
	}
	binary.LittleEndian.PutUint16(x[2:], uint16(len(x)-4))
	var out bytes.Buffer
	if err := member(&out, x, ""); err != nil {
		return nil, err
	}
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

func second[T any](_ T, err error) error { return err }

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
		if v, ok := s.m[l].get()[key]; ok {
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
		for k, v := range s.m[l].get() {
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
	for k, v := range s.m[loc].get() {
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
