// Package locale parses, canonicalizes and resolves Unicode locale
// identifiers (UTS #35, as used by ECMA-402 Intl): BCP 47 syntax with
// Unicode extensions, CLDR alias replacement, likely subtags (Maximize and
// Minimize), parent locales for data fallback, and lookup matching.
// Data is CLDR 48.2.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package locale

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
)

//go:embed data/locale.txt.gz
var dataGz []byte

var data struct {
	once      sync.Once
	likely    map[string]string
	langAlias map[string]string
	// pairFirst holds "lang-x" for each three-subtag langAlias source
	// "lang-x-y", so rules on two variants are tried only for variant
	// pairs that can match.
	pairFirst map[string]bool
	script    map[string]string
	region    map[string][]string
	variant   map[string]string
	parent    map[string]string
	ext       map[string]string // "u ca gregorian" -> "gregory"
	subdiv    map[string]string
	week      map[string]map[string]string // field -> region -> value
}

func load() {
	data.once.Do(func() {
		data.likely = make(map[string]string, 8192)
		data.langAlias = map[string]string{}
		data.pairFirst = map[string]bool{}
		data.script = map[string]string{}
		data.region = map[string][]string{}
		data.variant = map[string]string{}
		data.parent = map[string]string{}
		data.ext = map[string]string{}
		data.subdiv = map[string]string{}
		data.week = map[string]map[string]string{}
		zr, err := gzip.NewReader(bytes.NewReader(dataGz))
		if err != nil {
			panic(err)
		}
		// One string for all: the maps hold parts of it.
		var b strings.Builder
		b.Grow(int(binary.LittleEndian.Uint32(dataGz[len(dataGz)-4:]))) // gzip's ISIZE
		if _, err := io.Copy(&b, zr); err != nil {
			panic(err)
		}
		f := make([]string, 0, 16)
		for line := range strings.Lines(b.String()) {
			f = f[:0]
			for s := range strings.FieldsSeq(line) {
				f = append(f, s)
			}
			if len(f) < 2 || f[0] == "#" {
				continue
			}
			switch f[0] {
			case "L":
				data.likely[f[1]] = f[2]
			case "A":
				data.langAlias[f[1]] = f[2]
				if p := strings.Split(f[1], "-"); len(p) == 3 {
					data.pairFirst[p[0]+"-"+p[1]] = true
				}
			case "S":
				data.script[f[1]] = f[2]
			case "R":
				data.region[f[1]] = slices.Clone(f[2:])
			case "V":
				data.variant[f[1]] = f[2]
			case "P":
				data.parent[f[1]] = f[2]
			case "U":
				data.ext[f[1]+" "+f[2]+" "+f[3]] = f[4]
			case "D":
				data.subdiv[f[1]] = f[2]
			case "W":
				m := data.week[f[2]]
				if m == nil {
					m = map[string]string{}
					data.week[f[2]] = m
				}
				m[f[1]] = f[3]
			}
		}
	})
}

// Tag is a parsed Unicode locale identifier. Subtags are kept in
// canonical case (language lower, script title, region upper, the rest
// lower).
type Tag struct {
	Language string // "und" when absent
	Script   string
	Region   string
	Variants []string
	// Unicode extension (-u-): attributes and keywords.
	Attributes []string
	Keywords   []Keyword
	// Transformed extension (-t-).
	TLang   *Tag // language part, nil if absent
	TFields []Keyword
	// Other extensions by singleton, values joined by "-".
	Other map[byte]string
	// PrivateUse is the part after "-x-", joined by "-".
	PrivateUse string
}

// Keyword is an extension key and its (possibly empty) value.
type Keyword struct{ Key, Value string }

// ErrSyntax reports a malformed tag.
var ErrSyntax = errors.New("locale: invalid language tag")

func isAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func isDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z') {
			return false
		}
	}
	return true
}

func isLanguage(s string) bool {
	return isAlpha(s) && (len(s) >= 2 && len(s) <= 3 || len(s) >= 5 && len(s) <= 8)
}
func isScript(s string) bool { return len(s) == 4 && isAlpha(s) }
func isRegion(s string) bool {
	return len(s) == 2 && isAlpha(s) || len(s) == 3 && isDigit(s)
}
func isVariant(s string) bool {
	return isAlnum(s) && (len(s) >= 5 && len(s) <= 8 || len(s) == 4 && s[0] >= '0' && s[0] <= '9')
}

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

// Parse parses a Unicode BCP 47 locale identifier (the unicode_locale_id
// grammar of UTS #35 as restricted by ECMA-402: no extlang, no "root", no
// grandfathered tags) and normalizes case and order, without replacing
// aliases. "_" is accepted as a separator.
func Parse(s string) (Tag, error) {
	var t Tag
	if s == "" {
		return t, ErrSyntax
	}
	parts := strings.Split(strings.ReplaceAll(s, "_", "-"), "-")
	for _, p := range parts {
		if p == "" || len(p) > 8 || !isAlnum(p) {
			return t, ErrSyntax
		}
	}
	i, err := parseLangID(parts, 0, &t, false)
	if err != nil {
		return t, err
	}
	seen := map[byte]bool{}
	for i < len(parts) {
		p := strings.ToLower(parts[i])
		if len(p) != 1 {
			return t, ErrSyntax
		}
		single := p[0]
		if seen[single] {
			return t, ErrSyntax
		}
		seen[single] = true
		i++
		switch single {
		case 'u':
			i, err = parseU(parts, i, &t)
		case 't':
			i, err = parseT(parts, i, &t)
		case 'x':
			if i >= len(parts) {
				return t, ErrSyntax
			}
			t.PrivateUse = strings.ToLower(strings.Join(parts[i:], "-"))
			i = len(parts)
		default:
			start := i
			for i < len(parts) && len(parts[i]) >= 2 {
				i++
			}
			if i == start {
				return t, ErrSyntax
			}
			if t.Other == nil {
				t.Other = map[byte]string{}
			}
			t.Other[single] = strings.ToLower(strings.Join(parts[start:i], "-"))
		}
		if err != nil {
			return t, err
		}
	}
	return t, nil
}

// parseLangID parses unicode_language_id starting at parts[i].
func parseLangID(parts []string, i int, t *Tag, inT bool) (int, error) {
	if i >= len(parts) || !isLanguage(parts[i]) {
		return i, ErrSyntax
	}
	t.Language = strings.ToLower(parts[i])
	if t.Language == "root" && !inT {
		return i, ErrSyntax
	}
	i++
	if i < len(parts) && isScript(parts[i]) {
		t.Script = title(parts[i])
		i++
	}
	if i < len(parts) && isRegion(parts[i]) {
		t.Region = strings.ToUpper(parts[i])
		i++
	}
	seen := map[string]bool{}
	for i < len(parts) && isVariant(parts[i]) {
		v := strings.ToLower(parts[i])
		if seen[v] {
			return i, ErrSyntax
		}
		seen[v] = true
		t.Variants = append(t.Variants, v)
		i++
	}
	return i, nil
}

func isKey(s string) bool {
	return len(s) == 2 && isAlnum(s[:1]) && isAlpha(s[1:])
}

func parseU(parts []string, i int, t *Tag) (int, error) {
	start := i
	for i < len(parts) && len(parts[i]) >= 3 {
		t.Attributes = append(t.Attributes, strings.ToLower(parts[i]))
		i++
	}
	for i < len(parts) && isKey(parts[i]) {
		key := strings.ToLower(parts[i])
		i++
		vs := i
		for i < len(parts) && len(parts[i]) >= 3 {
			i++
		}
		t.Keywords = append(t.Keywords, Keyword{key, strings.ToLower(strings.Join(parts[vs:i], "-"))})
	}
	if i == start {
		return i, ErrSyntax
	}
	return i, nil
}

func isTKey(s string) bool {
	return len(s) == 2 && isAlpha(s[:1]) && isDigit(s[1:])
}

func parseT(parts []string, i int, t *Tag) (int, error) {
	start := i
	if i < len(parts) && isLanguage(parts[i]) {
		var tl Tag
		var err error
		i, err = parseLangID(parts, i, &tl, true)
		if err != nil {
			return i, err
		}
		tl.Language = strings.ToLower(tl.Language)
		tl.Script = strings.ToLower(tl.Script)
		tl.Region = strings.ToLower(tl.Region)
		t.TLang = &tl
	}
	for i < len(parts) && isTKey(parts[i]) {
		key := strings.ToLower(parts[i])
		i++
		vs := i
		for i < len(parts) && len(parts[i]) >= 3 {
			i++
		}
		if i == vs {
			return i, ErrSyntax
		}
		t.TFields = append(t.TFields, Keyword{key, strings.ToLower(strings.Join(parts[vs:i], "-"))})
	}
	if i == start {
		return i, ErrSyntax
	}
	return i, nil
}

// String serializes the tag in canonical order.
func (t Tag) String() string {
	var b strings.Builder
	b.WriteString(t.langID())
	type ext struct {
		s byte
		v string
	}
	var exts []ext
	if len(t.Attributes) > 0 || len(t.Keywords) > 0 {
		var u []string
		u = append(u, t.Attributes...)
		for _, k := range t.Keywords {
			u = append(u, k.Key)
			if k.Value != "" {
				u = append(u, k.Value)
			}
		}
		exts = append(exts, ext{'u', strings.Join(u, "-")})
	}
	if t.TLang != nil || len(t.TFields) > 0 {
		var x []string
		if t.TLang != nil {
			x = append(x, strings.ToLower(t.TLang.langID()))
		}
		for _, k := range t.TFields {
			x = append(x, k.Key, k.Value)
		}
		exts = append(exts, ext{'t', strings.Join(x, "-")})
	}
	for s, v := range t.Other {
		exts = append(exts, ext{s, v})
	}
	sort.Slice(exts, func(i, j int) bool { return exts[i].s < exts[j].s })
	for _, e := range exts {
		b.WriteByte('-')
		b.WriteByte(e.s)
		b.WriteByte('-')
		b.WriteString(e.v)
	}
	if t.PrivateUse != "" {
		b.WriteString("-x-")
		b.WriteString(t.PrivateUse)
	}
	return b.String()
}

// BaseName returns language[-script][-region][-variants], without
// extensions.
func (t Tag) BaseName() string { return t.langID() }

func (t Tag) langID() string {
	var b strings.Builder
	if t.Language == "" {
		b.WriteString("und")
	} else {
		b.WriteString(t.Language)
	}
	for _, s := range [2]string{t.Script, t.Region} {
		if s != "" {
			b.WriteByte('-')
			b.WriteString(s)
		}
	}
	for _, v := range t.Variants {
		b.WriteByte('-')
		b.WriteString(v)
	}
	return b.String()
}

// Keyword returns the value of a -u- keyword and whether it is present.
// A keyword without a value has value "".
func (t Tag) Keyword(key string) (string, bool) {
	for _, k := range t.Keywords {
		if k.Key == key {
			return k.Value, true
		}
	}
	return "", false
}

// SetKeyword sets or removes (value "-") a -u- keyword, keeping order.
// It builds a new Keywords slice, so copies of t are not changed.
func (t *Tag) SetKeyword(key, value string) {
	for i, k := range t.Keywords {
		if k.Key == key {
			if value == "-" {
				t.Keywords = append(t.Keywords[:i:i], t.Keywords[i+1:]...)
			} else {
				kw := append([]Keyword(nil), t.Keywords...)
				kw[i].Value = value
				t.Keywords = kw
			}
			return
		}
	}
	if value != "-" {
		kw := make([]Keyword, len(t.Keywords), len(t.Keywords)+1)
		copy(kw, t.Keywords)
		t.Keywords = append(kw, Keyword{key, value})
		sort.SliceStable(t.Keywords, func(i, j int) bool { return t.Keywords[i].Key < t.Keywords[j].Key })
	}
}

// Canonicalize parses s and returns its canonical form: aliases replaced
// (UTS #35 Annex C), variants and extensions sorted, "true" keyword values
// dropped. This is what Intl.getCanonicalLocales returns.
func Canonicalize(s string) (string, error) {
	t, err := Parse(s)
	if err != nil {
		return "", err
	}
	return t.Canonical().String(), nil
}

// Canonical returns t with aliases replaced and parts sorted.
func (t Tag) Canonical() Tag {
	load()
	c := t
	c.Variants = append([]string(nil), t.Variants...)
	replaceAliases(&c)
	sort.Strings(c.Variants)

	if len(t.Keywords) > 0 || len(t.Attributes) > 0 {
		c.Attributes = dedupSorted(t.Attributes)
		seen := map[string]bool{}
		c.Keywords = nil
		for _, k := range t.Keywords {
			if seen[k.Key] {
				continue // the first occurrence wins
			}
			seen[k.Key] = true
			v := k.Value
			if r, ok := data.ext["u "+k.Key+" "+v]; ok {
				v = r
			}
			if v == "true" {
				v = ""
			}
			if (k.Key == "rg" || k.Key == "sd") && v != "" {
				if r, ok := data.subdiv[v]; ok {
					v = strings.Fields(r)[0]
				}
			}
			c.Keywords = append(c.Keywords, Keyword{k.Key, v})
		}
		sort.SliceStable(c.Keywords, func(i, j int) bool { return c.Keywords[i].Key < c.Keywords[j].Key })
	}
	if t.TLang != nil {
		tl := *t.TLang
		tl.Script = title(tl.Script)
		tl.Region = strings.ToUpper(tl.Region)
		tl.Variants = append([]string(nil), tl.Variants...)
		replaceAliases(&tl)
		sort.Strings(tl.Variants)
		tl.Script = strings.ToLower(tl.Script)
		tl.Region = strings.ToLower(tl.Region)
		c.TLang = &tl
	}
	if len(t.TFields) > 0 {
		c.TFields = nil
		for _, k := range t.TFields {
			v := k.Value
			if r, ok := data.ext["t "+k.Key+" "+v]; ok {
				v = r
			}
			c.TFields = append(c.TFields, Keyword{k.Key, v})
		}
		sort.SliceStable(c.TFields, func(i, j int) bool { return c.TFields[i].Key < c.TFields[j].Key })
	}
	return c
}

func dedupSorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	j := 0
	for i, s := range out {
		if i == 0 || s != out[j-1] {
			out[j] = s
			j++
		}
	}
	return out[:j]
}

// replaceAliases applies the CLDR alias rules to the language id parts.
func replaceAliases(t *Tag) {
	for iter := 0; iter < 16; iter++ {
		if !applyLanguageRule(t) {
			break
		}
	}
	if t.Script != "" {
		if r, ok := data.script[t.Script]; ok {
			t.Script = r
		}
	}
	if t.Region != "" {
		if rs, ok := data.region[t.Region]; ok {
			t.Region = pickRegion(t, rs)
		}
	}
	for i, v := range t.Variants {
		if r, ok := data.variant[v]; ok {
			t.Variants[i] = r
		}
	}
	// Variant replacement may create a language rule match again
	// ("und-hepburn-heploc").
	for iter := 0; iter < 16; iter++ {
		if !applyLanguageRule(t) {
			break
		}
	}
	// Dedup variants after replacement.
	t.Variants = dedupSorted(t.Variants)
}

// pickRegion chooses among replacement regions for a split territory:
// the likely region of the language (and script) if it is one of them,
// else the first.
func pickRegion(t *Tag, rs []string) string {
	if len(rs) == 1 {
		return rs[0]
	}
	probe := Tag{Language: t.Language, Script: t.Script}
	if m, err := probe.Maximize(); err == nil {
		for _, r := range rs {
			if r == m.Region {
				return r
			}
		}
	}
	return rs[0]
}

// applyLanguageRule applies the best matching languageAlias rule: the one
// whose source has the most subtags (then the first alphabetically).
func applyLanguageRule(t *Tag) bool {
	type cand struct {
		src, repl string
		score     int
	}
	var best *cand
	try := func(src string, score int) {
		if r, ok := data.langAlias[src]; ok {
			if best == nil || score > best.score || score == best.score && src < best.src {
				best = &cand{src, r, score}
			}
		}
	}
	langs := []string{t.Language}
	if t.Language != "und" {
		langs = append(langs, "und")
	}
	for _, l := range langs {
		base := 0
		if l != "und" {
			base = 1
		}
		if l != "und" {
			try(l, base)
		}
		if t.Region != "" {
			try(l+"-"+t.Region, base+1)
		}
		if t.Script != "" {
			try(l+"-"+t.Script, base+1)
		}
		for _, v := range t.Variants {
			try(l+"-"+v, base+1)
			// Two-variant sources list the variants sorted. Trying
			// only pairs whose first variant starts such a source
			// keeps this linear in the number of variants.
			if data.pairFirst[l+"-"+v] {
				for _, w := range t.Variants {
					if v < w {
						try(l+"-"+v+"-"+w, base+2)
					}
				}
			}
			if t.Region != "" {
				try(l+"-"+t.Region+"-"+v, base+2)
			}
		}
	}
	if best == nil {
		return false
	}
	src, _ := parseRuleTag(best.src)
	repl, _ := parseRuleTag(best.repl)
	changed := false
	if repl.Language != "und" && repl.Language != t.Language {
		t.Language = repl.Language
		changed = true
	}
	if src.Script != "" || repl.Script != "" && t.Script == "" {
		if t.Script != repl.Script {
			t.Script = repl.Script
			changed = true
		}
	}
	if src.Region != "" || repl.Region != "" && t.Region == "" {
		if t.Region != repl.Region {
			t.Region = repl.Region
			changed = true
		}
	}
	if len(src.Variants) > 0 || len(repl.Variants) > 0 {
		var vs []string
		for _, v := range t.Variants {
			drop := false
			for _, sv := range src.Variants {
				if strings.EqualFold(v, sv) {
					drop = true
				}
			}
			if !drop {
				vs = append(vs, v)
			}
		}
		vs = append(vs, repl.Variants...)
		t.Variants = dedupSorted(vs)
		changed = true
	}
	// A rule whose replacement equals its source would loop.
	if best.src == best.repl {
		return false
	}
	return changed
}

// parseRuleTag parses an alias rule's source or replacement, where the
// language may be "und" and a second region may appear as a variant.
func parseRuleTag(s string) (Tag, error) {
	var t Tag
	parts := strings.Split(s, "-")
	t.Language = strings.ToLower(parts[0])
	for _, p := range parts[1:] {
		switch {
		case p == "x":
			return t, nil
		case isScript(p) && t.Script == "" && t.Region == "" && len(t.Variants) == 0:
			t.Script = title(p)
		case isRegion(p) && t.Region == "" && len(t.Variants) == 0:
			t.Region = strings.ToUpper(p)
		default:
			t.Variants = append(t.Variants, strings.ToLower(p))
		}
	}
	return t, nil
}

// Maximize adds likely subtags (UTS #35 "Add Likely Subtags").
func (t Tag) Maximize() (Tag, error) {
	load()
	lang := t.Language
	if lang == "" {
		lang = "und"
	}
	// Unknown script and region codes count as absent.
	in := t
	if in.Script == "Zzzz" {
		in.Script = ""
	}
	if in.Region == "ZZ" {
		in.Region = ""
	}
	t = in
	lookups := []struct{ l, s, r string }{
		{lang, t.Script, t.Region},
		{lang, "", t.Region},
		{lang, t.Script, ""},
		{lang, "", ""},
		{"und", t.Script, t.Region},
		{"und", t.Script, ""},
		{"und", "", t.Region},
		{"und", "", ""},
	}
	if lang == "und" {
		lookups = lookups[4:]
	}
	for _, k := range lookups {
		if k.l == "und" && lang != "und" && k.s == "" {
			// A language without likely-subtags data stays as it is
			// rather than becoming Latin/US through the root entry.
			continue
		}
		key := k.l
		if k.s != "" {
			key += "-" + k.s
		}
		if k.r != "" {
			key += "-" + k.r
		}
		v, ok := data.likely[key]
		if !ok {
			continue
		}
		m, _ := parseRuleTag(v)
		out := t
		out.Variants = append([]string(nil), t.Variants...)
		out.Language = lang
		if lang == "und" {
			out.Language = m.Language
		}
		if out.Script == "" {
			out.Script = m.Script
		}
		if out.Region == "" {
			out.Region = m.Region
		}
		return out, nil
	}
	return t, nil
}

// Minimize removes subtags that Maximize would add back (UTS #35 "Remove
// Likely Subtags", favoring the region).
func (t Tag) Minimize() (Tag, error) {
	max, err := t.Maximize()
	if err != nil {
		return t, err
	}
	for _, c := range []Tag{
		{Language: max.Language},
		{Language: max.Language, Region: max.Region},
		{Language: max.Language, Script: max.Script},
	} {
		m, _ := c.Maximize()
		if m.Language == max.Language && m.Script == max.Script && m.Region == max.Region {
			out := t
			out.Language, out.Script, out.Region = c.Language, c.Script, c.Region
			return out, nil
		}
	}
	return max, nil
}

// Parent returns the CLDR parent locale of a base name, for data
// inheritance: explicit parentLocales first, else the last subtag is
// removed. The parent of a language is "und" (root), and of "und" is "".
func Parent(baseName string) string {
	load()
	if baseName == "" || baseName == "und" {
		return ""
	}
	if p, ok := data.parent[baseName]; ok {
		if p == "root" {
			return "und"
		}
		return p
	}
	i := strings.LastIndexByte(baseName, '-')
	if i < 0 {
		return "und"
	}
	return baseName[:i]
}

// Lookup implements the RFC 4647 Lookup matcher used by ECMA-402's
// "lookup" locale matcher: for each requested locale in order, it tries
// the base name and its truncations (dropping a trailing single-letter
// subtag too) against available, and returns the first match, or "".
func Lookup(requested []string, available func(baseName string) bool) string {
	for _, r := range requested {
		t, err := Parse(r)
		if err != nil {
			continue
		}
		cand := t.Canonical().BaseName()
		for cand != "" {
			if available(cand) {
				return cand
			}
			i := strings.LastIndexByte(cand, '-')
			if i < 0 {
				break
			}
			cand = cand[:i]
			if j := strings.LastIndexByte(cand, '-'); j >= 0 && j == len(cand)-2 {
				cand = cand[:j]
			}
		}
	}
	return ""
}
