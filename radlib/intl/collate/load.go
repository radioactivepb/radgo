package collate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"io"
	"strings"
	"sync"
)

//go:embed data/rules.txt.gz
var rulesGz []byte

// bundle is one ICU coll/*.txt resource bundle.
type bundle struct {
	alias  string // %%ALIAS target
	parent string // %%Parent
	def    string // collations/default
	types  map[string]string
}

var (
	bundlesOnce sync.Once
	bundles     map[string]*bundle
)

func getBundles() map[string]*bundle {
	bundlesOnce.Do(loadBundles)
	return bundles
}

func loadBundles() {
	zr, err := gzip.NewReader(bytes.NewReader(rulesGz))
	if err != nil {
		panic(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		panic(err)
	}
	m := map[string]*bundle{}
	get := func(loc string) *bundle {
		b := m[loc]
		if b == nil {
			b = &bundle{types: map[string]string{}}
			m[loc] = b
		}
		return b
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 4)
		switch f[0] {
		case "A":
			get(f[1]).alias = f[2]
		case "P":
			get(f[1]).parent = f[2]
		case "T":
			// The bundle has a collations table. Lookup falls back to the
			// parent bundle either way (ures_getByKey), so this is unused.
		case "D":
			get(f[1]).def = f[2]
		case "R":
			get(f[1]).types[f[2]] = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t").Replace(f[3])
		case "L":
			get(f[1])
		}
	}
	bundles = m
}

// icuID converts a BCP 47 base name to an ICU locale ID.
func icuID(base string) string {
	if base == "" || base == "und" {
		return "root"
	}
	if strings.HasPrefix(base, "und-") {
		base = base[3:]
	}
	return strings.ReplaceAll(base, "-", "_")
}

func bcp47ID(id string) string {
	if id == "root" {
		return "und"
	}
	if strings.HasPrefix(id, "_") {
		id = "und" + id
	}
	return strings.ReplaceAll(id, "_", "-")
}

// openBundle finds the bundle ICU's ures_openNoDefault opens for a
// locale ID: the ID itself or its first existing truncation (following
// aliases), else root.
func openBundle(id string) string {
	bs := getBundles()
	for seen := 0; id != "" && seen < 16; seen++ {
		if b, ok := bs[id]; ok {
			if b.alias != "" {
				id = b.alias
				continue
			}
			return id
		}
		id = truncateID(id)
	}
	return "root"
}

func truncateID(id string) string {
	i := strings.LastIndexByte(id, '_')
	if i <= 0 {
		return ""
	}
	return id[:i]
}

// parentBundle is the next bundle in ICU's resource fallback.
func parentBundle(id string) string {
	if id == "root" {
		return ""
	}
	if b := getBundles()[id]; b != nil && b.parent != "" {
		return b.parent
	}
	if p := truncateID(id); p != "" {
		return openBundle(p)
	}
	return "root"
}

// findType looks up collations/<typ> in a bundle and its parents and
// returns the bundle that has it.
func findType(id, typ string) (string, string, bool) {
	for ; id != ""; id = parentBundle(id) {
		if r, ok := getBundles()[id].types[typ]; ok {
			return id, r, true
		}
	}
	return "", "", false
}

func defaultType(id string) string {
	for ; id != ""; id = parentBundle(id) {
		if d := getBundles()[id].def; d != "" {
			return d
		}
	}
	return "standard"
}

// collationTypes lists the types ICU's ucol_getKeywordValuesForLocale
// returns for a locale: the default type and every non-private type in
// the bundle and its parents.
func collationTypes(id string) map[string]bool {
	out := map[string]bool{}
	for id = openBundle(id); id != ""; id = parentBundle(id) {
		b := getBundles()[id]
		if b.def != "" {
			out[b.def] = true
		}
		for t := range b.types {
			if !strings.HasPrefix(t, "private-") {
				out[t] = true
			}
		}
	}
	return out
}

// Collation type names: BCP 47 -u-co- values and ICU's legacy names.
var legacyTypes = map[string]string{
	"phonebk": "phonebook",
	"trad":    "traditional",
	"dict":    "dictionary",
	"gb2312":  "gb2312han",
}

func legacyType(co string) string {
	if l, ok := legacyTypes[co]; ok {
		return l
	}
	return co
}

func bcp47Type(typ string) string {
	for k, v := range legacyTypes {
		if v == typ {
			return k
		}
	}
	return typ
}

// loaded is what ICU's CollationLoader finds for a locale and type: the
// rules (from the bundle that has them), the valid locale and the type
// that was loaded (empty for the root collation).
type loaded struct {
	rulesLoc string // bundle of the rules; "" for the root collation
	typ      string
	rules    string
	valid    string // ICU ID of the valid locale
	validTyp string // collation keyword of the valid locale ("" = none)
}

// loadTailoring follows ICU's CollationLoader::loadTailoring.
func loadTailoring(id, typ string) loaded {
	// ures_getByKey(bundle, "collations") falls back to the parent
	// bundles, so a bundle without its own table (fr, en) gets root's.
	valid := openBundle(id)
	def := defaultType(valid)
	const (
		triedSearch = 1 << iota
		triedDefault
		triedStandard
	)
	tried := 0
	if typ == "" {
		typ = def
	}
	mark := func() {
		if typ == def {
			tried |= triedDefault
		}
		if typ == "search" {
			tried |= triedSearch
		}
		if typ == "standard" {
			tried |= triedStandard
		}
	}
	mark()
	for {
		at, rules, ok := findType(valid, typ)
		if ok {
			l := loaded{typ: typ, valid: valid}
			if typ != def {
				l.validTyp = typ
			}
			if at == "root" && typ == "standard" {
				return l
			}
			l.rulesLoc, l.rules = at, rules
			return l
		}
		switch {
		case tried&triedSearch == 0 && len(typ) > 6 && strings.HasPrefix(typ, "search"):
			typ = "search"
		case tried&triedDefault == 0:
			typ = def
		case tried&triedStandard == 0:
			typ = "standard"
		default:
			return loaded{valid: valid}
		}
		mark()
	}
}

// importRules returns the rules for [import tag] (ICU's
// CollationLoader::loadRules).
func importRules(tag string) (string, error) {
	base, co := tag, ""
	if i := strings.Index(tag, "-u-"); i >= 0 {
		base = tag[:i]
		ext := tag[i+3:]
		if j := strings.Index(ext, "co-"); j == 0 || j > 0 && ext[j-1] == '-' {
			co = ext[j+3:]
			// The type runs to the next two-letter key.
			parts := strings.Split(co, "-")
			k := 1
			for k < len(parts) && len(parts[k]) > 2 {
				k++
			}
			co = strings.Join(parts[:k], "-")
		}
	}
	typ := "standard"
	if co != "" {
		typ = strings.ToLower(legacyType(co))
	}
	id := openBundle(icuID(base))
	_, rules, ok := findType(id, typ)
	if !ok {
		return "", errors.New("no collation type " + typ)
	}
	return rules, nil
}

type tailoring struct {
	t   *table
	set settings
}

var tailorings sync.Map // rulesLoc+"/"+typ -> *tailoring

// buildTailoring builds (once) the collation for loaded rules.
func buildTailoring(l loaded) (*tailoring, error) {
	if l.rulesLoc == "" {
		return rootTailoring(), nil
	}
	key := l.rulesLoc + "/" + l.typ
	if v, ok := tailorings.Load(key); ok {
		return v.(*tailoring), nil
	}
	t, err := buildRules(l.rules)
	if err != nil {
		return nil, err
	}
	v, _ := tailorings.LoadOrStore(key, t)
	return v.(*tailoring), nil
}

var (
	rootTailOnce sync.Once
	rootTail     *tailoring
)

func rootTailoring() *tailoring {
	rootTailOnce.Do(func() {
		r := getRoot()
		rootTail = &tailoring{t: &table{root: r}, set: defaultSettings(r)}
	})
	return rootTail
}

// buildRules builds a tailoring from LDML collation rules.
func buildRules(rules string) (t *tailoring, err error) {
	r := getRoot()
	set := defaultSettings(r)
	b := newBuilder(r, &set)
	defer func() {
		if e := recover(); e != nil {
			re, ok := e.(ruleError)
			if !ok {
				panic(e)
			}
			t, err = nil, re
		}
	}()
	p := &ruleParser{b: b, load: importRules}
	p.parse(rules)
	if len(b.t.m) == 0 {
		return &tailoring{t: &table{root: r}, set: set}, nil
	}
	b.makeTailoredCEs()
	b.finalize()
	return &tailoring{t: b.t, set: set}, nil
}
