package fontset

import (
	"git.radon.win/radon/radlib-go/v2/font/shape"
	"git.radon.win/radon/radlib-go/v2/web/css"
)

// FeatureSetting is one entry of font-feature-settings (property or
// @font-face descriptor): an OpenType feature tag and its value.
type FeatureSetting struct {
	// Tag is four printable ASCII characters (U+20 to U+7E), such as
	// "liga" or "ss01". The parsers reject other tags.
	Tag string
	// Value is 0 (off), 1 (on, also "on") or an alternate index.
	Value uint32
}

// Variation is one axis setting of font-variation-settings, or a value
// that font matching applies (wght, wdth, slnt, ital, opsz). Values are
// in the axis's own user units (wght 1 to 1000, wdth percent, slnt
// degrees with OpenType's sign: negative leans forward).
type Variation struct {
	// Tag is four printable ASCII characters, such as "wght".
	Tag string
	// Value is the axis value in the axis's user units.
	Value float32
}

// Variants holds the font-variant-* longhands. The zero value is
// "normal" for every longhand, which enables and disables nothing.
// The comment on each constant below gives the OpenType features it
// turns on (=1) or off (=0); ResolveFeatures applies them.
type Variants struct {
	Ligatures  Ligatures    // font-variant-ligatures
	Caps       Caps         // font-variant-caps
	Numeric    Numeric      // font-variant-numeric
	EastAsian  EastAsian    // font-variant-east-asian
	Position   Position     // font-variant-position
	Alternates Alternates   // font-variant-alternates
	Emoji      EmojiVariant // font-variant-emoji
}

// Ligatures is font-variant-ligatures as bits. Zero is normal. A value
// sets at most one bit of each pair (common, discretionary, historical,
// contextual); the parsers reject both.
type Ligatures uint16

// Ligature bits.
const (
	LigNone            Ligatures = 1 << iota // none: liga, clig, dlig, hlig, calt = 0; stands alone
	LigCommon                                // common-ligatures: liga, clig = 1
	LigNoCommon                              // no-common-ligatures: liga, clig = 0
	LigDiscretionary                         // discretionary-ligatures: dlig = 1
	LigNoDiscretionary                       // no-discretionary-ligatures: dlig = 0
	LigHistorical                            // historical-ligatures: hlig = 1
	LigNoHistorical                          // no-historical-ligatures: hlig = 0
	LigContextual                            // contextual: calt = 1
	LigNoContextual                          // no-contextual: calt = 0
)

// Caps is font-variant-caps. Zero is normal. Synthesis of small caps
// when the font lacks the features is not done in Stage 1.
type Caps uint8

// Caps values.
const (
	CapsNormal    Caps = iota // normal: nothing
	CapsSmall                 // small-caps: smcp = 1
	CapsAllSmall              // all-small-caps: c2sc, smcp = 1
	CapsPetite                // petite-caps: pcap = 1
	CapsAllPetite             // all-petite-caps: c2pc, pcap = 1
	CapsUnicase               // unicase: unic = 1
	CapsTitling               // titling-caps: titl = 1
)

// Numeric is font-variant-numeric as bits. Zero is normal. Lining and
// oldstyle exclude each other, as do proportional and tabular, and the
// two fraction kinds.
type Numeric uint16

// Numeric bits.
const (
	NumLining            Numeric = 1 << iota // lining-nums: lnum = 1
	NumOldstyle                              // oldstyle-nums: onum = 1
	NumProportional                          // proportional-nums: pnum = 1
	NumTabular                               // tabular-nums: tnum = 1
	NumDiagonalFractions                     // diagonal-fractions: frac = 1
	NumStackedFractions                      // stacked-fractions: afrc = 1
	NumOrdinal                               // ordinal: ordn = 1
	NumSlashedZero                           // slashed-zero: zero = 1
)

// EastAsian is font-variant-east-asian as bits. Zero is normal. At most
// one of the JIS and simplified/traditional bits, and one of the width
// bits, is set.
type EastAsian uint16

// East Asian bits.
const (
	EAJIS78             EastAsian = 1 << iota // jis78: jp78 = 1
	EAJIS83                                   // jis83: jp83 = 1
	EAJIS90                                   // jis90: jp90 = 1
	EAJIS04                                   // jis04: jp04 = 1
	EASimplified                              // simplified: smpl = 1
	EATraditional                             // traditional: trad = 1
	EAFullWidth                               // full-width: fwid = 1
	EAProportionalWidth                       // proportional-width: pwid = 1
	EARuby                                    // ruby: ruby = 1
)

// Position is font-variant-position. Zero is normal. Synthesized
// sub/superscripts (font-synthesis-position) are not done in Stage 1.
type Position uint8

// Position values.
const (
	PositionNormal Position = iota // normal: nothing
	PositionSub                    // sub: subs = 1
	PositionSuper                  // super: sups = 1
)

// Alternates is font-variant-alternates. Stage 1 supports
// historical-forms only; the functional values (stylistic(), styleset()
// and the rest) need @font-feature-values, which is not implemented
// (DESIGN.md open question 8). The zero value is normal.
type Alternates struct {
	// HistoricalForms is historical-forms: hist = 1.
	HistoricalForms bool
}

// EmojiVariant is font-variant-emoji. It changes which font a cluster
// prefers (colour emoji or text), not shaping features. Zero is normal.
type EmojiVariant uint8

// Emoji variant values.
const (
	EmojiNormal  EmojiVariant = iota // normal: emoji presentation per Unicode (Emoji_Presentation, VS15, VS16)
	EmojiText                        // text: prefer text (monochrome) fonts unless VS16 follows
	EmojiEmoji                       // emoji: prefer colour emoji fonts unless VS15 follows
	EmojiUnicode                     // unicode: like normal, but VS15/VS16 decide over the property
)

// ResolveFeatures returns the shaping features for text in face with
// style st, following CSS Fonts 4 section 7.2 ("Feature and variation
// precedence") steps 1, 7, 10, 11 and 13: the shaper's defaults are not
// listed (font/shape applies them); then the face's font-feature-settings
// descriptor; then font-variant-* and font-kerning; then letter-spacing
// disabling liga, clig, dlig, hlig and calt; then font-feature-settings.
// Later entries override earlier ones for the same tag; the result has
// one entry per tag, whole-text ranges (Start and End zero), in a stable
// order. vertical adds vert/vrt2 handling per the writing mode and
// switches kern to vkrn.
//
// The mapping of each variant value to tags is in the comments on the
// Ligatures, Caps, Numeric, EastAsian, Position and Alternates constants,
// taken from the property definitions. font-kerning: none sets kern = 0
// (vkrn = 0 when vertical), normal sets kern = 1, auto leaves the
// shaper's default. face may be nil (an installed font has no descriptor
// features); st nil means the initial style.
//
// It is a pure function, safe for concurrent use; the result is a fresh
// slice the caller owns. UsedFont.Features already holds its result, so
// most callers never call it.
func ResolveFeatures(face *FontFace, st *Description, vertical bool) []shape.Feature {
	panic("unimplemented")
}

// ParseFeatureSettings parses a font-feature-settings value (property or
// @font-face descriptor) given as component values from web/css:
// "normal" gives (nil, nil); otherwise a comma list of
// <string> [<integer [0,∞]> | on | off]?, where a missing value means 1.
// Tags must be four printable ASCII characters; a duplicate tag keeps the
// last value. An invalid list is an error wrapping ErrSyntax and returns
// nil (the caller uses "normal").
func ParseFeatureSettings(v []css.Value) ([]FeatureSetting, error) { panic("unimplemented") }

// ParseVariationSettings parses font-variation-settings (property or
// descriptor): "normal" gives (nil, nil); otherwise a comma list of
// <string> <number>. Errors wrap ErrSyntax; var() gives ErrNotComputed.
func ParseVariationSettings(v []css.Value) ([]Variation, error) { panic("unimplemented") }

// ParseVariants reads the seven font-variant-* longhands from s (the
// font-variant shorthand is already expanded by the cascade).
// Unparsable longhands are normal and are reported in the error, which
// joins one ErrSyntax wrapper per longhand; the Variants are usable
// either way.
func ParseVariants(s StyleSource) (Variants, error) { panic("unimplemented") }
