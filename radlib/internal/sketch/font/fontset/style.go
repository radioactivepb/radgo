package fontset

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// Errors from the CSS value parsers in this package.
var (
	// ErrSyntax reports a property or descriptor value that does not match
	// its grammar. The cascade has normally rejected these already; the
	// parsers check again and fail closed.
	ErrSyntax = errors.New("fontset: invalid value")
	// ErrNotComputed reports a value that still holds something the
	// caller must compute first: var(), a relative unit, or calc() with
	// unresolved percentages.
	ErrNotComputed = errors.New("fontset: value not computed")
)

// Generic is a CSS generic font family. The zero value, GenericNone,
// marks a named family.
type Generic uint8

// Generic families of CSS Fonts 4 section 2.1.3, plus Emoji (see Family).
// Each maps to installed families through Library.GenericFamilies; the
// per-platform tables are in DESIGN.md ("Generic families").
const (
	GenericNone Generic = iota // not generic: Family.Name holds the name
	Serif                      // serif
	SansSerif                  // sans-serif
	Monospace                  // monospace
	Cursive                    // cursive
	Fantasy                    // fantasy
	SystemUI                   // system-ui: the platform's UI font
	Math                       // math: a font with an OpenType MATH table
	// Emoji is the colour emoji family. CSS Fonts 4 dropped the emoji
	// generic in favour of font-variant-emoji; it is recognized as an
	// unquoted identifier only, as Chrome and Safari do (DESIGN.md open
	// question 6).
	Emoji
	UISerif     // ui-serif: the platform's serif UI font; absent on Linux, then skipped
	UISansSerif // ui-sans-serif
	UIMonospace // ui-monospace
	UIRounded   // ui-rounded; absent outside macOS, then skipped
	// Script-specific generics, written generic(fangsong) and so on.
	// When no installed font fits, the family is skipped (not mapped to
	// serif), as the spec says for incomplete generics.
	Fangsong // generic(fangsong): Chinese fangsong style
	Kai      // generic(kai): Chinese kai style
	KhmerMul // generic(khmer-mul): Khmer mul style
	Nastaliq // generic(nastaliq): Arabic-script nastaliq style
)

// String returns the CSS spelling ("sans-serif", "generic(kai)"), or ""
// for GenericNone.
func (g Generic) String() string { panic("unimplemented") }

// Family is one entry of a font-family list: a generic family or a
// family name.
type Family struct {
	// Generic is the generic family, or GenericNone for a named family.
	Generic Generic
	// Name is the family name as written (quotes removed, identifiers
	// joined by single spaces). Empty when Generic is set. Names compare
	// with Unicode default caseless matching without normalization (CSS
	// Fonts 4 section 5.1), see EqualFamily.
	Name string
}

// EqualFamily reports whether two family names match under CSS Fonts 4
// "localized name matching": Unicode full case folding (CaseFolding.txt
// statuses C and F), no normalization, no language tailoring. Go's
// strings.EqualFold uses simple folding only, so "Straße" and "STRASSE"
// are equal here but not there.
func EqualFamily(a, b string) bool { panic("unimplemented") }

// SlantKind is the kind of a font-style value.
type SlantKind uint8

// Slant kinds. The zero value is SlantNormal.
const (
	SlantNormal  SlantKind = iota // normal (upright); matched as oblique 0deg
	SlantItalic                   // italic
	SlantOblique                  // oblique <angle>
)

// DefaultObliqueAngle is the angle, in degrees, of "oblique" written
// without one, and of synthetic italic.
const DefaultObliqueAngle = 14

// Slant is a computed font-style value.
type Slant struct {
	// Kind is normal, italic or oblique.
	Kind SlantKind
	// Angle is the oblique angle in degrees, -90 to 90, positive leaning
	// forward. It is used only when Kind is SlantOblique. "oblique" with
	// no angle computes to DefaultObliqueAngle. "left" and "right"
	// compute to oblique with the UA's angle for the writing direction
	// and are resolved by the caller.
	Angle float32
}

// Synthesis is the computed font-synthesis value, as bits that forbid.
// The zero value allows everything, the initial value ("weight style
// small-caps position").
type Synthesis uint8

// Synthesis bits.
const (
	NoSynthWeight Synthesis = 1 << iota // font-synthesis-weight: none; no synthetic bold
	NoSynthStyle                        // font-synthesis-style: none; no synthetic italic or oblique
	// SynthObliqueOnly is font-synthesis-style: oblique-only: an oblique
	// request may be synthesized, an italic one may not.
	SynthObliqueOnly
	NoSynthSmallCaps // font-synthesis-small-caps: none (Stage 1 never synthesizes small caps)
	NoSynthPosition  // font-synthesis-position: none (Stage 1 never synthesizes sub/super)
)

// Kerning is font-kerning. The zero value is KerningAuto.
type Kerning uint8

// Kerning values.
const (
	KerningAuto   Kerning = iota // auto: the shaper's default (kern on)
	KerningNormal                // normal: kern = 1
	KerningNone                  // none: kern = 0
)

// Description is a font request: the computed font properties of an
// element, everything font matching and feature resolution read. Build
// one with [ComputeDescription] from a cascade style, or fill it
// directly (only Families, Size and Weight are needed for plain text).
//
// The zero value is the initial font with no families and size 0: it
// matches the Library's default family, and Runs over it produce fonts of
// size 0 (nothing visible). Every zero field means that property's
// initial value.
//
// Ownership: Set.Match keeps a copy of the Description (slices
// included) as its cache key, so the caller may reuse or change its
// Description after the call.
type Description struct {
	// Families is the font-family list. Empty means the user agent's
	// default (Library Options.DefaultFamily, normally serif).
	Families []Family
	// Size is the computed font-size in CSS px. Negative is treated as 0.
	Size float32
	// Weight is the computed font-weight, 1 to 1000; 0 means 400. bolder
	// and lighter must be resolved against the parent first (see
	// RelativeWeight).
	Weight float32
	// Width is the computed font-width (font-stretch) as a percentage;
	// 0 means 100.
	Width float32
	// Slant is font-style.
	Slant Slant
	// Synthesis is what font-synthesis forbids; zero allows all.
	Synthesis Synthesis
	// Kerning is font-kerning.
	Kerning Kerning
	// Variants is font-variant-* (all longhands).
	Variants Variants
	// FeatureSettings is font-feature-settings, in declaration order;
	// nil is "normal".
	FeatureSettings []FeatureSetting
	// VariationSettings is font-variation-settings; nil is "normal".
	// Carried to UsedFont.Variations; see DESIGN.md "Variable fonts".
	VariationSettings []Variation
	// NoOpticalSizing is font-optical-sizing: none. The zero value is
	// auto.
	NoOpticalSizing bool
	// LanguageOverride is font-language-override as an OpenType language
	// system tag ("TRK "); empty is normal.
	LanguageOverride string
	// Language is the content language of the element (from lang or
	// xml:lang, BCP 47), used for generic family choice, fallback and
	// the shaper's language. Empty means unknown: the Set's default
	// language is used.
	Language string
	// LetterSpaced is true when letter-spacing is not zero, which turns
	// off optional ligatures (CSS Fonts 4 section 7.2 step 11).
	LetterSpaced bool
}

// RelativeWeight resolves bolder (delta > 0) or lighter (delta < 0)
// against the inherited weight with the table of CSS Fonts 4 section
// 2.2 (for example bolder of 400 is 700, lighter of 400 is 100). delta 0
// returns inherited unchanged; inherited 0 means 400.
func RelativeWeight(inherited float32, delta int) float32 { panic("unimplemented") }

// StyleSource is where ComputeDescription reads property values.
// *cascade.Style (web/css/cascade) satisfies it; tests can use a map.
type StyleSource interface {
	// Value returns the computed value of a longhand property as
	// web/css component values, or nil if unknown.
	Value(name string) []css.Value
}

// ComputeDescription reads the font longhands (font-family, font-weight,
// font-width, font-style, font-synthesis-*, font-kerning,
// font-variant-*, font-feature-settings, font-variation-settings,
// font-optical-sizing, font-language-override) from s and returns the
// Description. It does not keep s. sizePx is the computed font-size in
// CSS px, which layout
// computes (it needs the parent's size and the root's). parent is the
// parent element's Description, used for bolder and lighter; nil means the
// initial values. lang is the element's content language.
//
// A property whose value does not parse is taken from its initial value
// and reported in the returned error (errors.Join of ErrSyntax or
// ErrNotComputed wrappers naming the property); the Description is still
// usable.
func ComputeDescription(s StyleSource, parent *Description, sizePx float32, lang string) (Description, error) {
	panic("unimplemented")
}

// ParseFamilyList parses a font-family value (property or the
// family-name part of the font shorthand). Unquoted identifier sequences
// are joined with single spaces; CSS-wide keywords and the generic
// keywords are not family names unless quoted.
func ParseFamilyList(v []css.Value) ([]Family, error) { panic("unimplemented") }
