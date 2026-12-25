package property

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// A Property describes a CSS property.
type Property struct {
	// Name is the property name, lowercase.
	Name string
	// Initial is the initial value as written in the specification
	// ("0", "auto", "see individual properties" for shorthands).
	Initial string
	// Inherited reports whether the property inherits by default.
	Inherited bool
	// Longhands lists a shorthand's longhand properties in canonical
	// order; it is nil for longhands.
	Longhands []string

	def    string
	once   sync.Once
	syntax *Syntax
}

// NewProperty returns a property with the given value definition
// syntax, for [Registry.Add]. It panics if def does not parse, so it is
// for definitions written in the program; use [ParseProperty] for others.
func NewProperty(name, def, initial string, inherited bool, longhands ...string) *Property {
	p, err := ParseProperty(name, def, initial, inherited, longhands...)
	if err != nil {
		panic("property: invalid syntax for " + name + ": " + def)
	}
	return p
}

// ParseProperty is like [NewProperty] but returns an error wrapping
// ErrSyntaxDefinition, instead of panicking, when def does not parse.
func ParseProperty(name, def, initial string, inherited bool, longhands ...string) (*Property, error) {
	s, err := ParseSyntax(def)
	if err != nil {
		return nil, fmt.Errorf("%w for %s: %s", err, name, def)
	}
	p := &Property{Name: strings.ToLower(name), Initial: initial, Inherited: inherited, Longhands: longhands, def: def}
	p.once.Do(func() { p.syntax = s })
	return p, nil
}

// Syntax returns the property's value definition, or nil if it could
// not be parsed.
func (p *Property) Syntax() *Syntax {
	p.once.Do(func() {
		s, err := ParseSyntax(p.def)
		if err == nil {
			p.syntax = s
		}
	})
	return p.syntax
}

// IsShorthand reports whether the property is a shorthand.
func (p *Property) IsShorthand() bool { return len(p.Longhands) > 0 }

// A Registry holds property and value type definitions. [Standard] is
// the registry of standard CSS; [NewRegistry] layers additions (custom
// properties registered with @property, vendor properties, new types)
// over a parent without changing it.
//
// A Registry is safe for concurrent use. Create one with NewRegistry; the
// zero value is not usable.
type Registry struct {
	parent *Registry
	mu     sync.RWMutex
	props  map[string]*Property
	types  map[string]*typeEntry
	// expanders holds custom shorthand expanders (SetExpander).
	expanders map[string]Expander
}

type typeEntry struct {
	def    string
	once   sync.Once
	syntax *Syntax
}

func (t *typeEntry) get() *Syntax {
	t.once.Do(func() {
		s, err := ParseSyntax(t.def)
		if err == nil {
			t.syntax = s
		}
	})
	return t.syntax
}

type propertyRecord struct {
	name, def, initial string
	inherited          bool
	longhands          string
}

var (
	standardOnce sync.Once
	standard     *Registry
)

// Standard returns the registry of standard CSS properties and types,
// generated from the W3C's machine-readable specification data
// (webref). It is shared and read-only; use [NewRegistry] to extend it.
func Standard() *Registry {
	standardOnce.Do(func() {
		r := &Registry{props: make(map[string]*Property, len(propertyData)), types: make(map[string]*typeEntry, len(typeData))}
		for i := range propertyData {
			d := &propertyData[i]
			p := &Property{Name: d.name, Initial: d.initial, Inherited: d.inherited, def: d.def}
			if o, ok := propertyOverrides[d.name]; ok {
				p.def, p.Initial = o[0], o[1]
			}
			if inh, ok := inheritedOverrides[d.name]; ok {
				p.Inherited = inh
			}
			if d.longhands != "" {
				p.Longhands = strings.Fields(d.longhands)
				for j, l := range p.Longhands {
					if a, ok := legacyNames[l]; ok {
						p.Longhands[j] = a
					}
				}
			}
			r.props[d.name] = p
		}
		for _, x := range extraProperties {
			if r.props[x.name] == nil {
				r.props[x.name] = &Property{Name: x.name, Initial: x.initial, Inherited: x.inherited, def: x.def}
			}
		}
		for _, t := range typeData {
			r.types[strings.ToLower(t[0])] = &typeEntry{def: t[1]}
		}
		for name, def := range overrides {
			r.types[name] = &typeEntry{def: def}
		}
		standard = r
	})
	return standard
}

// legacyNames maps old names that browsers still treat as the property
// itself to the specification's current name.
var legacyNames = map[string]string{
	"font-stretch": "font-width",
}

// propertyOverrides replaces the definition and initial value of
// properties whose newest draft redefines them in ways browsers do not
// follow.
var propertyOverrides = map[string][2]string{
	// css-animations-2 turns animation-delay into a shorthand of
	// animation-delay-start/-end; browsers keep the level 1 longhand.
	"animation-delay": {"<time>#", "0s"},
	// css-fill-stroke-3 turns fill and stroke into shorthands modelled
	// on background; browsers keep the SVG 2 longhands.
	// SVG keeps optimizeSpeed and optimizeQuality, which css-images-3
	// lists as aliases for compatibility (Firefox parses them in CSS too).
	"image-rendering": {"auto | smooth | high-quality | pixelated | crisp-edges | optimizeSpeed | optimizeQuality", "auto"},
	"fill":            {"<paint>", "black"},
	"stroke":          {"<paint>", "none"},
	// Browsers take the bare numbers that SVG allows in its attributes in
	// style sheets too, which css-fill-stroke-3 leaves out.
	"stroke-width":      {"[ <length-percentage [0,∞]> | <line-width> ]# | <number [0,∞]>", "1px"},
	"stroke-dashoffset": {"<length-percentage> | <number>", "0"},
	"stroke-dasharray":  {"none | [ <length-percentage [0,∞]> | <number [0,∞]> ]+#", "none"},
}

// inheritedOverrides corrects inheritance where webref's data follows a
// draft that browsers do not.
var inheritedOverrides = map[string]bool{
	"fill": true, "stroke": true,
}

// extraProperties are properties browsers implement that webref's CSS
// data lacks (SVG 2 defines them outside its property index).
var extraProperties = []propertyRecord{
	{name: "stop-color", def: "<color>", initial: "black"},
	{name: "stop-opacity", def: "<'opacity'>", initial: "1"},
	{name: "color-rendering", def: "auto | optimizeSpeed | optimizeQuality", initial: "auto", inherited: true},
}

// overrides replaces webref type definitions that are written in prose
// or that need adjusting to be matched by grammar.
var overrides = map[string]string{
	"general-enclosed":      "<function-token> | ( <any-value>? )",
	"pseudo-class-selector": ": <ident-token> | : <function-token>",
	"3d-position":           "<position> [ / [ front | center | back | <length-percentage> | [ front | back ] <length-percentage> ] ]?",
	"counter-name":          "<custom-ident>",
	// SVG 2's <paint>, which browsers implement, rather than
	// css-fill-stroke-3's image-based one.
	"paint":               "none | <color> | <url> [ none | <color> ]? | context-fill | context-stroke",
	"counter-style-name":  "<custom-ident>",
	"opentype-tag":        "<string>",
	"palette-identifier":  "<dashed-ident>",
	"outline-line-style":  "none | dotted | dashed | solid | double | groove | ridge | inset | outset",
	"size-keyword":        "auto | min-content | max-content | fit-content | stretch",
	"try-tactic":          "flip-block || flip-inline || flip-start || flip-x || flip-y",
	"timeline-range-name": "cover | contain | entry | exit | entry-crossing | exit-crossing | scroll | view",
	// css-shapes radii (webref's <radial-size> is the gradient one).
	"circle()":     "circle( <shape-radius>? [ at <position> ]? )",
	"ellipse()":    "ellipse( <shape-radius>{1,2}? [ at <position> ]? )",
	"shape-radius": "<length-percentage [0,∞]> | closest-side | farthest-side",
	// The shape rect() and the legacy clip rect() share a name.
	"rect()":            "rect( [ <length-percentage> | auto ]{4} [ round <'border-radius'> ]? ) | rect( <top> , <right> , <bottom> , <left> )",
	"top":               "<length> | auto",
	"right":             "<length> | auto",
	"bottom":            "<length> | auto",
	"left":              "<length> | auto",
	"url-set":           "<image-set()>",
	"age":               "child | young | old",
	"gender":            "male | female | neutral",
	"decibel":           "<dimension>",
	"semitones":         "<dimension>",
	"voice-family-name": "<string> | <custom-ident>+",
	"transform-function": "<matrix()> | <translate()> | <translatex()> | <translatey()> | <scale()> | <scalex()> | <scaley()> | " +
		"<rotate()> | <skew()> | <skewx()> | <skewy()> | <matrix3d()> | <translate3d()> | <translatez()> | " +
		"<scale3d()> | <scalez()> | <rotate3d()> | <rotatex()> | <rotatey()> | <rotatez()> | <perspective()>",
}

// NewRegistry returns an empty registry whose lookups fall back to
// parent (usually [Standard]).
func NewRegistry(parent *Registry) *Registry {
	return &Registry{parent: parent, props: map[string]*Property{}, types: map[string]*typeEntry{}}
}

// Add adds or replaces a property. It panics on the shared [Standard]
// registry.
func (r *Registry) Add(p *Property) {
	if r == standard {
		panic("property: Add on the Standard registry; use NewRegistry")
	}
	r.mu.Lock()
	r.props[p.Name] = p
	r.mu.Unlock()
}

// AddType adds or replaces a value type ("my-length" for
// <my-length>), with its value definition.
func (r *Registry) AddType(name, def string) error {
	if r == standard {
		panic("property: AddType on the Standard registry; use NewRegistry")
	}
	if _, err := ParseSyntax(def); err != nil {
		return err
	}
	r.mu.Lock()
	r.types[strings.ToLower(name)] = &typeEntry{def: def}
	r.mu.Unlock()
	return nil
}

// Lookup returns the named property, or nil. Legacy aliases such as
// -webkit-transform and grid-gap return the property they stand for,
// whose Name is the standard name.
func (r *Registry) Lookup(name string) *Property {
	name = strings.ToLower(name)
	if a, ok := aliasData[name]; ok {
		name = a
	} else if a, ok := legacyNames[name]; ok {
		name = a
	}
	for ; r != nil; r = r.parent {
		r.mu.RLock()
		p := r.props[name]
		r.mu.RUnlock()
		if p != nil {
			return p
		}
	}
	return nil
}

// Type returns the definition of the named value type (without the
// angle brackets), or nil if it is unknown or built in.
func (r *Registry) Type(name string) *Syntax {
	for ; r != nil; r = r.parent {
		r.mu.RLock()
		t := r.types[name]
		r.mu.RUnlock()
		if t != nil {
			return t.get()
		}
	}
	return nil
}

// Names returns the names of all properties, sorted.
func (r *Registry) Names() []string {
	seen := map[string]bool{}
	var out []string
	for ; r != nil; r = r.parent {
		r.mu.RLock()
		for n := range r.props {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
		r.mu.RUnlock()
	}
	sort.Strings(out)
	return out
}

// IsWideKeyword reports whether the values are a single CSS-wide
// keyword: initial, inherit, unset, revert or revert-layer.
func IsWideKeyword(vs []css.Value) (string, bool) {
	ts := nonWS(vs)
	if len(ts) != 1 || ts[0].Type != css.Ident {
		return "", false
	}
	switch kw := strings.ToLower(ts[0].Value); kw {
	case "initial", "inherit", "unset", "revert", "revert-layer":
		return kw, true
	}
	return "", false
}

// HasVar reports whether the values contain a var(), env() or attr()
// function at any depth, so that they can only be checked after
// substitution.
func HasVar(vs []css.Value) bool {
	for _, v := range vs {
		if v.Type == css.Function {
			switch strings.ToLower(v.Value) {
			case "var", "env", "attr", "if", "inherit":
				return true
			}
		}
		if len(v.Children) > 0 && HasVar(v.Children) {
			return true
		}
	}
	return false
}

// Valid reports whether vs is a valid value for the named property at
// parse time: a CSS-wide keyword, a value containing var() (checked
// after substitution), any value for a custom property (--*), or a
// value matching the property's grammar. Unknown properties are
// invalid, and so is a value whose match runs out of the
// [DefaultMaxSteps] budget.
func (r *Registry) Valid(name string, vs []css.Value) bool {
	if strings.HasPrefix(name, "--") {
		return true
	}
	if _, ok := IsWideKeyword(vs); ok {
		return true
	}
	if len(nonWS(vs)) == 0 {
		return false
	}
	p := r.Lookup(name)
	if p == nil {
		return false
	}
	if HasVar(vs) {
		return true
	}
	s := p.Syntax()
	return s != nil && r.Match(s, vs)
}
