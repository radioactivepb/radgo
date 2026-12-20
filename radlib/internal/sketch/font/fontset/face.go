package fontset

import (
	"git.radon.win/radon/radgo/radlib/web/css"
)

// Range is a closed interval of a font-weight (1 to 1000) or font-width
// (percent) descriptor. The zero Range is "auto": for matching it acts as
// the normal value (400, 100%) and it does not clamp variation values.
// A single value v is Range{v, v}. Lo <= Hi always holds in Ranges this
// package builds: reversed descriptor ranges are swapped when parsed, and
// an explicit width of 0% is stored as the smallest positive float32 so
// that it is not mistaken for auto.
type Range struct {
	// Lo and Hi are the inclusive ends: CSS weight numbers (1 to 1000)
	// for font-weight, percentages for font-width.
	Lo, Hi float32
}

// IsAuto reports whether r is the zero Range.
func (r Range) IsAuto() bool { return r == Range{} }

// SlantRange is a font-style descriptor or the style of an installed
// face. The zero SlantRange (Set false) is "auto": matched as normal,
// and it does not clamp slnt or ital variation values.
type SlantRange struct {
	// Set is false for auto; the parsers and the installed font scan set
	// it for every explicit style, "normal" included.
	Set bool
	// Kind is SlantNormal, SlantItalic or SlantOblique. A normal face
	// matches as oblique 0deg (CSS Fonts 4 section 5.2 step 4.2).
	Kind SlantKind
	// Lo and Hi are the oblique angles in degrees (positive leans
	// forward) when Kind is SlantOblique; zero otherwise. Lo <= Hi.
	Lo, Hi float32
}

// RuneRange is an inclusive range of code points, Lo <= Hi.
type RuneRange struct {
	Lo, Hi rune // first and last code point
}

// RangeSet is a set of code points as sorted, non-overlapping,
// non-adjacent ranges. A nil or empty RangeSet in a FontFace means all of
// Unicode (U+0-10FFFF), the unicode-range initial value; a RangeSet that
// matches nothing is represented by FontFace.NoRange instead, so the zero
// value never hides a face by accident.
type RangeSet []RuneRange

// Contains reports whether r is in s, by binary search. An empty set
// contains nothing; see FontFace.Covers for the "empty means everything"
// rule. s must be normalized (as ParseUnicodeRange returns it).
func (s RangeSet) Contains(r rune) bool { panic("unimplemented") }

// ParseUnicodeRange parses a unicode-range descriptor value (the tokens
// web/css produces with UnicodeRange tokens enabled, as it does for this
// descriptor). Ranges are clamped to U+10FFFF, inverted ranges are
// invalid, and the result is normalized. A list with any invalid entry is
// an error (the descriptor is then ignored and the face keeps all of
// Unicode, as browsers do). At most Limits.MaxRangesPerFace input ranges
// are read. Errors wrap ErrSyntax.
func ParseUnicodeRange(v []css.Value) (RangeSet, error) { panic("unimplemented") }

// FontDisplay is the font-display descriptor. The zero value is DisplayAuto.
type FontDisplay uint8

// FontDisplay values.
// The periods are those of the font-display timeline, with "short" and
// "extremely small" from SetOptions.Timeline (3 s and 100 ms by default).
const (
	DisplayAuto     FontDisplay = iota // auto: same as block
	DisplayBlock                       // block: short block period, infinite swap
	DisplaySwap                        // swap: extremely small block, infinite swap
	DisplayFallback                    // fallback: extremely small block, short swap
	DisplayOptional                    // optional: extremely small block, no swap
)

// Format is the format() hint of a src entry.
type Format uint8

// Formats. FormatNone means no format() was given, so the source is
// tried and sniffed. FormatUnsupported means format() named something
// this package cannot load (embedded-opentype, svg, an unknown string);
// such entries are skipped without a fetch.
const (
	FormatNone        Format = iota // no format(): fetch and sniff the bytes
	FormatWOFF2                     // format(woff2)
	FormatWOFF                      // format(woff)
	FormatTrueType                  // format(truetype)
	FormatOpenType                  // format(opentype)
	FormatCollection                // format(collection): .ttc or .otc
	FormatUnsupported               // anything else: skipped
)

// Tech is the set of tech() requirements of a src entry, as bits.
type Tech uint16

// Tech bits. An entry is used only if every bit it requires is in
// SupportedTech.
const (
	TechFeaturesOpenType Tech = 1 << iota // tech(features-opentype): supported
	TechFeaturesAAT                       // tech(features-aat): not supported
	TechFeaturesGraphite                  // tech(features-graphite): not supported
	TechColorCOLRv0                       // tech(color-COLRv0): supported
	TechColorCOLRv1                       // tech(color-COLRv1): supported
	TechColorSVG                          // tech(color-SVG): not supported
	TechColorSbix                         // tech(color-sbix): supported
	TechColorCBDT                         // tech(color-CBDT): supported
	TechVariations                        // tech(variations): not supported until sfnt has variations
	TechPalettes                          // tech(palettes): supported (font/color reads CPAL)
	TechIncremental                       // tech(incremental): not supported
	// An unknown tech() keyword makes the entry unusable; the parser
	// records it as TechUnknown.
	TechUnknown
)

// SupportedTech is what font/shape and font/color can render today: no
// AAT, Graphite, SVG glyphs, variations or incremental transfer.
const SupportedTech = TechFeaturesOpenType | TechColorCOLRv0 | TechColorCOLRv1 |
	TechColorSbix | TechColorCBDT | TechPalettes

// Source is one entry of an @font-face src list.
type Source struct {
	// Local is the name in local(...), matched against installed fonts'
	// full names and PostScript names (not family names), case
	// insensitively. Empty for a url() source.
	Local string
	// URL is the absolute URL of a url() source, resolved against the
	// style sheet's URL. Empty for a local() source.
	URL string
	// Format is the format() hint; FormatNone when absent.
	Format Format
	// Tech is the union of the tech() requirements; zero when absent.
	Tech Tech
}

// Usable reports whether the source is worth trying: a local name, or a
// URL whose format is not FormatUnsupported and whose tech bits are all
// supported.
func (s Source) Usable() bool {
	if s.Local != "" {
		return true
	}
	return s.URL != "" && s.Format != FormatUnsupported && s.Tech&^SupportedTech == 0
}

// Override is a font metric override descriptor (ascent-override,
// descent-override, line-gap-override, size-adjust) as a fraction: 0.9
// for 90%. The zero value is "normal" (no override).
type Override struct {
	Set   bool    // the descriptor was given and valid
	Value float32 // the fraction of the used font size; 0 or more
}

// FontFace is one candidate face for matching: an installed face or an
// @font-face rule (the spec's "font face"; the script-visible FontFace
// object will wrap one). Its fields are immutable once it is handed to a
// Library or Set; its load state lives in the Set or Library that owns
// it.
//
// Build @font-face faces with ParseFontFace; installed faces come from
// the Library. A hand-built FontFace (tests, bundled fonts) needs at
// least Family, and Sources or Installed.
//
// The zero FontFace has an empty Family and so matches no family name.
type FontFace struct {
	// Family is the family name: the font-family descriptor for
	// @font-face, the typographic family name for installed fonts.
	Family string
	// Weight is the font-weight descriptor, or the installed font's OS/2
	// weight as a single value.
	Weight Range
	// Width is the font-width (font-stretch) descriptor, or the installed
	// font's OS/2 width class mapped to a percentage (sfnt proposal P3).
	Width Range
	// Slant is the font-style descriptor, or the installed font's style.
	Slant SlantRange
	// UnicodeRange limits the characters the face is used for; empty
	// means all (see RangeSet).
	UnicodeRange RangeSet
	// NoRange marks a unicode-range that matched nothing, so the face is
	// never used.
	NoRange bool

	// The fields below are @font-face only; zero for installed faces.

	// Sources is the src list in order; the first that loads wins.
	Sources []Source
	// Display is font-display.
	Display FontDisplay
	// FeatureSettings is the font-feature-settings descriptor; nil is
	// normal.
	FeatureSettings []FeatureSetting
	// VariationSettings is the font-variation-settings descriptor.
	VariationSettings []Variation
	// LanguageOverride is the font-language-override descriptor, an
	// OpenType language system tag; empty is normal.
	LanguageOverride string
	// NamedInstance is font-named-instance; stored, not applied until
	// font/sfnt reads fvar instances.
	NamedInstance string
	// Ascent, Descent and LineGap are ascent-override, descent-override
	// and line-gap-override; SizeAdjust is size-adjust, which scales the
	// used font size.
	Ascent, Descent, LineGap, SizeAdjust Override

	// Installed is the file of an installed face, nil for @font-face.
	Installed *InstalledFile

	// Order is the face's position among the @font-face rules of its Set
	// (cascade order), used for composite faces, which are tried in
	// reverse order. Zero for installed faces.
	Order int
}

// InstalledFile locates an installed face and carries what the scan
// learned about it. The Library fills it in; it is immutable.
type InstalledFile struct {
	// Path is the absolute path of the font file.
	Path string
	// Index is the face index in a collection (.ttc/.otc), else 0.
	Index int
	// FullNames and PSName are what local() matches. FullNames holds
	// every localized full name the name table has (sfnt proposal P2 in
	// DESIGN.md); until then, the English one.
	FullNames []string
	// PSName is the PostScript name (name ID 6).
	PSName string
	// Families holds every localized family name for matching;
	// FontFace.Family is the preferred one.
	Families []string
	// Color reports colour glyph tables (COLR, CBDT, sbix), for emoji
	// fallback.
	Color bool
	// Variable reports an fvar table: the file is rendered at its default
	// instance (DESIGN.md "Variable fonts").
	Variable bool
}

// Covers reports whether r is inside the face's unicode-range. It does
// not consult the font's character map; see Font.Coverage. Safe for
// concurrent use (FontFace is immutable).
func (f *FontFace) Covers(r rune) bool {
	if f.NoRange {
		return false
	}
	return len(f.UnicodeRange) == 0 || f.UnicodeRange.Contains(r)
}

// ParseFontFace builds a FontFace from an @font-face rule (as returned by
// cascade.Cascade.AtRules("font-face")), resolving url() sources against
// base (the style sheet's URL; empty base leaves relative URLs
// unresolvable, which makes those sources unusable).
//
// Descriptors: font-family (required), src (required), font-style,
// font-weight, font-width and its alias font-stretch, unicode-range,
// font-display, font-feature-settings, font-variation-settings,
// font-language-override, font-named-instance, ascent-override,
// descent-override, line-gap-override, size-adjust. Unknown descriptors
// are ignored; an invalid value drops that descriptor (initial value),
// except font-family and src, whose invalidity drops the rule: the error
// is then non-nil (wrapping ErrSyntax) and the FontFace nil. Duplicate
// descriptors: the last valid one wins. Reversed ranges ("700 300") are
// swapped. The FontFace does not refer to rule afterwards; the caller
// owns it until it passes it to Set.SetFaces.
//
// limits bounds the work on hostile style sheets; nil means
// DefaultLimits.
func ParseFontFace(rule *css.Rule, base string, limits *Limits) (*FontFace, error) {
	panic("unimplemented")
}

// MatchStyle runs CSS Fonts 4 section 5.2 step 4 (font-width, then
// font-style, then font-weight) over the faces of one family and returns
// the faces left in the matching set, in their input order. Faces with
// identical descriptors and different unicode-range (a composite face)
// survive together. It returns nil only when faces is empty.
//
// The returned Match also gives the matched value of each axis, used to
// set variation values (clamped to the face's ranges unless they are
// auto) and to decide synthesis: SynthBold when st asks for 600 or more
// and the matched weight is below 600 (and synthesis allows), SynthSlant
// when st asks for italic or oblique and the match is normal (and
// synthesis allows; oblique-only forbids it for italic requests).
//
// st nil means the initial style. MatchStyle is a pure function, safe
// for concurrent use; it does not keep faces or st. The conformance
// tests drive it directly with the descriptors of the WPT matching
// tests.
func MatchStyle(faces []*FontFace, st *Description) Match { panic("unimplemented") }

// Match is the result of MatchStyle.
type Match struct {
	// Faces is the remaining matching set; Faces[len-1] is the
	// composite's last rule, tried first.
	Faces []*FontFace
	// Width (percent) and Weight (1 to 1000) are the matched values:
	// the value inside the chosen faces' ranges closest to the request.
	Width, Weight float32
	// Slant is the matched style (for an oblique range, the matched
	// angle).
	Slant Slant
	// SynthBold asks for synthetic bold.
	SynthBold bool
	// SynthSlant is the synthetic oblique shear angle in degrees, 0 for
	// none (DefaultObliqueAngle for a synthesized italic).
	SynthSlant float32
}
