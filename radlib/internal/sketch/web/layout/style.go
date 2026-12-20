package layout

import (
	"git.radon.win/radon/radlib-go/v2/internal/sketch/web/layout/internal/fontset"
	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/cascade"
)

// ComputedStyle is an element's computed CSS values in typed form: what
// layout and paint read. [Computer.Style] builds it from a
// [cascade.Style] whose values went through the Computer's hook, so
// absolute, font-relative and viewport lengths are already CSS px,
// colours are absolute (except currentcolor, kept as a flag) and border
// widths are snapped. Percentages, auto and the content-based keywords
// stay symbolic: they are used values, resolved during layout against
// the containing block.
//
// Units: every Unit field is CSS px (see [Unit]). Sides are physical,
// indexed Top, Right, Bottom, Left: the cascade already mapped logical
// properties (margin-inline-start ...) to physical ones.
//
// A value that does not fit its typed field (a grammar layout does not
// know yet) takes the property's initial value, or the parent's for an
// inherited property: "invalid at computed-value time" in CSS Values 4.
// A field is never half-filled.
//
// The zero ComputedStyle is not a valid style (its font description is
// empty); start from [InitialStyle]. A ComputedStyle is immutable once
// built: boxes share them (anonymous boxes share their parent's
// inherited values) and any goroutine may read them.
type ComputedStyle struct {
	// Display decides what boxes the element generates.
	Display Display
	// Position, Float and Clear are positioning and floating (Stage 1b;
	// in 1a they are read but laid out as static and none).
	Position Positioning
	Float    Float
	Clear    Clear
	// Content is the content property of a ::before, ::after or
	// ::marker style; nil means normal or none (no generated box,
	// except normal on ::marker, which shows the list marker).
	Content []ContentItem

	// Width, Height and the min and max sizes apply to the content box,
	// or to the border box with BoxSizing BorderBox. MaxWidth and
	// MaxHeight are LengthNone when there is no maximum.
	Width, Height       Length
	MinWidth, MinHeight Length
	MaxWidth, MaxHeight Length
	BoxSizing           BoxSizing
	AspectRatio         AspectRatio
	// Margin and Padding may be percentages of the containing block's
	// width (both axes, CSS 2 8.3 and 8.4). Padding is never negative.
	Margin  [4]Length
	Padding [4]Length
	// BorderWidth is already snapped to device pixels and 0 when the
	// side's style is none or hidden.
	BorderWidth [4]Unit
	BorderStyle [4]BorderStyle
	BorderColor [4]Color
	// Inset is top, right, bottom, left for positioned boxes.
	Inset  [4]Length
	ZIndex ZIndex

	// OverflowX and OverflowY are already paired (see [Overflow]).
	OverflowX, OverflowY Overflow
	ScrollbarGutter      ScrollbarGutter
	Visibility           Visibility
	PointerEvents        PointerEvents
	UserSelect           UserSelect

	// WritingMode and Direction set the axes and the inline base
	// direction; UnicodeBidi how the element takes part in bidi.
	WritingMode WritingMode
	Direction   Direction
	UnicodeBidi UnicodeBidi
	// WhiteSpace and TextWrap are the white-space longhands.
	WhiteSpace   WhiteSpaceCollapse
	TextWrap     TextWrapMode
	TabSize      TabSize
	WordBreak    WordBreak
	OverflowWrap OverflowWrap
	LineBreak    LineBreak
	Hyphens      Hyphens
	// HyphenateChar is the hyphenate-character string; "" means auto
	// (U+2010 when the font has it, else "-").
	HyphenateChar string
	TextAlign     TextAlign
	// TextAlignLast is AlignAuto unless set: the last line then follows
	// TextAlign, with justify becoming start.
	TextAlignLast TextAlign
	// TextIndent applies to the first line; a percentage is of the
	// containing block's width.
	TextIndent    Length
	TextTransform TextTransform
	// LetterSpacing and WordSpacing are added after each grapheme
	// cluster and each word separator; normal is 0. They may be
	// negative.
	LetterSpacing Unit
	WordSpacing   Unit
	LineHeight    LineHeight
	VerticalAlign VerticalAlign
	// Font is the font request for font/fontset, from
	// fontset.ComputeDescription: families, size (CSS px), weight,
	// width, slant, synthesis, variants, feature and variation settings,
	// language. OpenType features are resolved per matched face by
	// fontset (they depend on @font-face descriptors), so they are not a
	// field here.
	Font fontset.Description
	// FontSize is the computed font-size, the same value as the size in
	// Font, as a Unit for layout arithmetic.
	FontSize       Unit
	TextDecoration TextDecoration
	// Color is the color property, which currentcolor refers to. It is
	// never Current.
	Color Color

	// Paint-only values: changing them needs a repaint, never a
	// relayout (see [ComputedStyle.Diff]).

	// Background lists background layers top first, as CSS writes
	// them; BgColor paints below the last.
	Background []BackgroundLayer
	BgColor    Color
	// Opacity is 0 (transparent) to 1.
	Opacity   float32
	Outline   Outline
	BoxShadow []Shadow
	ListStyle ListStyle
	// Raw is the cascade result the style was built from. Paint reads
	// the properties Stage 1 keeps untyped through it (transform,
	// filter, clip-path, mix-blend-mode, border-radius, object-fit,
	// image-rendering). Not nil in styles built by [Computer.Style].
	Raw *cascade.Style
}

// InitialStyle returns a new style with every property at its initial
// value, as for an element on which nothing is declared and nothing
// inherits. Callers may modify the result before sharing it.
func InitialStyle() *ComputedStyle { panic("unimplemented") }

// StyleDiff says how much work a style change causes. Values are
// ordered: each includes the work of the ones before it.
type StyleDiff uint8

const (
	// DiffNone: the styles are equal for layout and paint.
	DiffNone StyleDiff = iota
	// DiffPaint: only paint-only values differ (colours, backgrounds,
	// opacity, outline, shadows, visibility between visible and
	// hidden): repaint, keep fragments.
	DiffPaint
	// DiffLayout: sizes, margins, fonts or text properties differ:
	// relay out the box (and reshape its text when font or text
	// properties changed).
	DiffLayout
	// DiffRebuild: display, position, float, content or list-style
	// differ: regenerate the boxes of the element (and its parent's
	// children, since anonymous wrapping may change).
	DiffRebuild
)

// Diff compares s with old, the box's previous style, and returns the
// least work that brings the layout up to date. A nil old gives
// DiffRebuild. It reads both styles and changes neither.
func (s *ComputedStyle) Diff(old *ComputedStyle) StyleDiff { panic("unimplemented") }

// Display is a CSS display value split into its parts (CSS Display 3):
// "block" is {OutsideBlock, InsideFlow}, "inline-block" is
// {OutsideInline, InsideFlowRoot}, "list-item" sets ListItem, "none" and
// "contents" set Box. The zero value is "inline".
type Display struct {
	Outside  DisplayOutside
	Inside   DisplayInside
	ListItem bool
	Box      DisplayBox
	// TablePart says which internal table type (table-row,
	// table-cell, ...) when Inside is InsideTablePart: the keyword
	// without "table-", such as "row" or "cell". Stage 2.
	TablePart string
}

// DisplayOutside is the outer display type: how the box takes part in
// its parent's formatting context.
type DisplayOutside uint8

const (
	// OutsideInline: the box sits in a line (inline, inline-block).
	OutsideInline DisplayOutside = iota
	// OutsideBlock: the box stacks vertically (block, list-item).
	OutsideBlock
	// OutsideRunIn: run-in, laid out as block in Stage 1.
	OutsideRunIn
)

// DisplayInside is the inner display type: what formatting context the
// box gives its children. Stage 1 implements InsideFlow and
// InsideFlowRoot. The others are Stage 2: until then an element with
// one of them is laid out as InsideFlowRoot (inline-flex and inline-grid
// as inline-block, table parts as blocks) and a Diagnostic is recorded,
// so pages degrade to stacked blocks instead of vanishing.
type DisplayInside uint8

const (
	// InsideFlow: normal flow; establishes a BFC only when something
	// else requires it (floats, overflow, the root).
	InsideFlow DisplayInside = iota
	// InsideFlowRoot: normal flow in a new block formatting context.
	InsideFlowRoot
	// InsideTable, InsideFlex, InsideGrid, InsideRuby: Stage 2.
	InsideTable
	InsideFlex
	InsideGrid
	InsideRuby
	// InsideTablePart: an internal table display type; see
	// [Display.TablePart]. Stage 2.
	InsideTablePart
)

// DisplayBox is the box-suppressing part of display.
type DisplayBox uint8

const (
	// DisplayBoxNormal: the element generates boxes as its other
	// display parts say.
	DisplayBoxNormal DisplayBox = iota
	// DisplayNone: no boxes for the element or its descendants.
	DisplayNone
	// DisplayContents: no box for the element; its children are laid
	// out as if they were its parent's.
	DisplayContents
)

// Positioning is the CSS position property. (The name [Position] is a
// DOM caret position; see query.go.) Static and Relative are Stage 1a;
// Absolute, Fixed and Sticky are Stage 1b.
type Positioning uint8

const (
	// PositionStatic: normal flow; insets are ignored.
	PositionStatic Positioning = iota
	// PositionRelative: normal flow, then shifted by the insets
	// without affecting other boxes.
	PositionRelative
	// PositionAbsolute: out of flow, placed against the nearest
	// positioned ancestor's padding box.
	PositionAbsolute
	// PositionFixed: out of flow, placed against the viewport; does
	// not scroll with the document.
	PositionFixed
	// PositionSticky: normal flow, shifted while scrolling to stay
	// inside its scrollport; the compositor applies the shift.
	PositionSticky
)

// Float is the CSS float property (Stage 1b). Logical values
// (inline-start, inline-end) are already mapped to Left or Right by the
// direction.
type Float uint8

const (
	// FloatNone: not floated.
	FloatNone Float = iota
	// FloatLeft and FloatRight: taken out of flow and moved to that
	// side, with line boxes flowing around.
	FloatLeft
	FloatRight
)

// Clear is the CSS clear property, mapped to physical sides: the box
// moves below earlier floats on those sides.
type Clear uint8

const (
	// ClearNone: no clearance.
	ClearNone Clear = iota
	// ClearLeft, ClearRight, ClearBoth: clear floats on that side.
	ClearLeft
	ClearRight
	ClearBoth
)

// LengthKind says what a [Length] holds.
type LengthKind uint8

const (
	// LengthAuto: auto. The zero Length.
	LengthAuto LengthKind = iota
	// LengthFixed: Fixed CSS px.
	LengthFixed
	// LengthPercent: Percent of the basis.
	LengthPercent
	// LengthCalc: Fixed + Percent% of the basis, or Math when it does
	// not reduce to that form.
	LengthCalc
	// LengthNone: none (max-width, max-height).
	LengthNone
	// LengthMinContent, LengthMaxContent: the box's intrinsic sizes.
	LengthMinContent
	LengthMaxContent
	// LengthFitContent: fit-content; with an argument
	// (fit-content(<length-percentage>)), Fixed and Percent hold it.
	LengthFitContent
	// LengthStretch: stretch (also -webkit-fill-available).
	LengthStretch
	// LengthNormal: normal, for properties whose initial keyword is
	// normal (text-decoration-thickness from-font maps here too).
	LengthNormal
)

// Length is a computed <length-percentage> or one of the sizing
// keywords. The zero Length is auto.
type Length struct {
	Kind LengthKind
	// Fixed is the CSS px part (Units).
	Fixed Unit
	// Percent is the percentage part: 50 means 50%.
	Percent float32
	// Math is a calc() that does not reduce to Fixed + Percent (min(),
	// max() or clamp() mixing % and px). Layout evaluates it with
	// css.Math.Eval and css.MathEnv{Percent: basis} once the basis is
	// known. Nil otherwise. Immutable.
	Math *css.Math
}

// Resolve returns the used value of l in CSS px against a percentage
// basis (CSS px). When definite is false the basis is indefinite: a
// Length with a percentage then gives ok false, as CSS 2 10.5 makes
// percentage heights of indefinite containers behave as auto. Auto and
// the keyword kinds give ok false; callers handle them by the rules of
// the property.
func (l Length) Resolve(basis Unit, definite bool) (v Unit, ok bool) { panic("unimplemented") }

// BoxSizing is the CSS box-sizing property: which box Width and Height
// size.
type BoxSizing uint8

const (
	// ContentBox: Width and Height are the content box (the initial
	// value).
	ContentBox BoxSizing = iota
	// BorderBox: Width and Height include padding and border.
	BorderBox
)

// AspectRatio is the CSS aspect-ratio property. The zero value is auto.
type AspectRatio struct {
	// Auto is set for "auto" and "auto <ratio>": a replaced element's
	// natural ratio wins when it has one.
	Auto bool
	// Ratio is width/height; 0 when no ratio is given.
	Ratio float32
}

// BorderStyle is a CSS border-style, also used for outline-style and
// text-decoration-style.
type BorderStyle uint8

const (
	// BorderNone: no border; its width computes to 0.
	BorderNone BorderStyle = iota
	// BorderHidden: like none, and wins in table border conflicts.
	BorderHidden
	// BorderSolid through BorderOutset are the drawn styles.
	BorderSolid
	BorderDashed
	BorderDotted
	BorderDouble
	BorderGroove
	BorderRidge
	BorderInset
	BorderOutset
	// BorderAuto: outline-style auto (a focus ring), and wavy for
	// text-decoration-style.
	BorderAuto
)

// Color is an absolute colour or currentcolor. The zero Color is
// transparent black.
type Color struct {
	// Value is the colour (any CSS Color 4 space); ignored when Current
	// is set.
	Value css.Color
	// Current means currentcolor: paint uses the element's
	// [ComputedStyle.Color].
	Current bool
}

// ZIndex is the CSS z-index property. The zero value is z-index: 0, not
// auto; [InitialStyle] sets Auto.
type ZIndex struct {
	Auto  bool
	Value int32
}

// Overflow is one axis of the CSS overflow property. Hidden, Scroll and
// Auto make the box a scroll container; Visible and Clip do not. The
// two axes are already paired: when one axis is Visible or Clip and the
// other is not, Visible became Auto and Clip became Hidden (CSS Overflow
// 3).
type Overflow uint8

const (
	// OverflowVisible: content may paint outside the box.
	OverflowVisible Overflow = iota
	// OverflowHidden: clipped; scrollable by script and focus only.
	OverflowHidden
	// OverflowClip: clipped, never scrollable, no scroll container.
	OverflowClip
	// OverflowScroll: clipped, scrollable, scrollbars always shown.
	OverflowScroll
	// OverflowAuto: clipped, scrollable, scrollbars when needed.
	OverflowAuto
)

// ScrollbarGutter is the CSS scrollbar-gutter property; it only matters
// with classic scrollbars ([Config.ScrollbarWidth] > 0).
type ScrollbarGutter uint8

const (
	// GutterAuto: space for a scrollbar only when one is shown.
	GutterAuto ScrollbarGutter = iota
	// GutterStable: always reserve the space at the inline end.
	GutterStable
	// GutterStableBothEdges: reserve it at both inline edges.
	GutterStableBothEdges
)

// Visibility is the CSS visibility property.
type Visibility uint8

const (
	// Visible: painted and hit-testable.
	Visible Visibility = iota
	// Hidden: laid out but not painted or hit.
	Hidden
	// Collapse: as Hidden outside tables (Stage 2 for tables).
	Collapse
)

// PointerEvents is the CSS pointer-events property as it applies to
// HTML content.
type PointerEvents uint8

const (
	// PointerAuto: hit-testable.
	PointerAuto PointerEvents = iota
	// PointerNone: never the target of a hit test; content below is.
	PointerNone
)

// UserSelect is the CSS user-select property; caret and selection
// queries honour it.
type UserSelect uint8

const (
	// SelectAuto: text selection follows the parent.
	SelectAuto UserSelect = iota
	// SelectText: text can be selected.
	SelectText
	// SelectNone: text cannot be selected.
	SelectNone
	// SelectContain: a selection started inside stays inside.
	SelectContain
	// SelectAll: the element is selected as a whole.
	SelectAll
)

// UnicodeBidi is the CSS unicode-bidi property: how an inline element
// takes part in the bidi algorithm (CSS Writing Modes 3 2.2). Layout
// turns it into the matching bidi control characters around the
// element's content.
type UnicodeBidi uint8

const (
	// BidiNormal: no embedding level of its own.
	BidiNormal UnicodeBidi = iota
	// BidiEmbed: a new embedding level in the element's direction.
	BidiEmbed
	// BidiIsolate: like embed, isolated from the surrounding text.
	BidiIsolate
	// BidiOverride: the element's direction is forced on its
	// characters.
	BidiOverride
	// BidiIsolateOverride: isolate and override.
	BidiIsolateOverride
	// BidiPlaintext: an isolate whose direction comes from its own
	// text (first strong character).
	BidiPlaintext
)

// WhiteSpaceCollapse is the CSS white-space-collapse longhand (the
// white-space shorthand sets it and text-wrap-mode).
type WhiteSpaceCollapse uint8

const (
	// CollapseSpaces: spaces and newlines collapse to one space
	// (white-space: normal, nowrap).
	CollapseSpaces WhiteSpaceCollapse = iota
	// Preserve: spaces, tabs and newlines are kept (pre, pre-wrap).
	Preserve
	// PreserveBreaks: newlines kept, spaces collapse (pre-line).
	PreserveBreaks
	// PreserveSpaces: spaces kept, newlines become spaces.
	PreserveSpaces
	// BreakSpaces: like Preserve, and spaces never hang: a line can
	// break after each one.
	BreakSpaces
)

// TextWrapMode is the CSS text-wrap-mode longhand.
type TextWrapMode uint8

const (
	// Wrap: lines break at soft wrap opportunities.
	Wrap TextWrapMode = iota
	// NoWrap: lines break only at forced breaks.
	NoWrap
)

// TabSize is the CSS tab-size property: a number of space advances, or
// a length when Length is not zero. Initial: 8 spaces.
type TabSize struct {
	Spaces float32
	Length Unit
}

// WordBreak is the CSS word-break property. The deprecated break-word
// value computes to WordBreakNormal with OverflowWrap Anywhere, as CSS
// Text 3 says.
type WordBreak uint8

const (
	// WordBreakNormal: break where UAX #14 allows.
	WordBreakNormal WordBreak = iota
	// BreakAll: also break between letters (not CJK punctuation).
	BreakAll
	// KeepAll: no breaks between letters, also in CJK.
	KeepAll
	// WordBreakAutoPhrase: auto-phrase, laid out as normal until a
	// phrase breaker exists (Stage 2).
	WordBreakAutoPhrase
)

// OverflowWrap is the CSS overflow-wrap property: what happens to a word
// longer than the line.
type OverflowWrap uint8

const (
	// OverflowWrapNormal: the word overflows.
	OverflowWrapNormal OverflowWrap = iota
	// BreakWord: the word breaks at a grapheme boundary; min-content
	// still counts whole words.
	BreakWord
	// Anywhere: like BreakWord, and min-content counts the pieces.
	Anywhere
)

// LineBreak is the CSS line-break property: how strictly CJK breaking
// rules apply.
type LineBreak uint8

const (
	// LineBreakAuto: the UA's default (Normal).
	LineBreakAuto LineBreak = iota
	// LineBreakLoose: the fewest restrictions (newspapers, narrow
	// columns).
	LineBreakLoose
	// LineBreakNormal: the common rules.
	LineBreakNormal
	// LineBreakStrict: no break before small kana and prolonged sound
	// marks.
	LineBreakStrict
	// LineBreakAnywhere: a break between every grapheme cluster.
	LineBreakAnywhere
)

// Hyphens is the CSS hyphens property.
type Hyphens uint8

const (
	// HyphensManual: break only at soft hyphens (U+00AD). The initial
	// value, hence zero.
	HyphensManual Hyphens = iota
	// HyphensNone: never hyphenate, even at soft hyphens.
	HyphensNone
	// HyphensAuto: also hyphenate with the dictionary for the
	// element's language ([Config.Hyphenator]).
	HyphensAuto
)

// TextAlign is a CSS text-align or text-align-last value. match-parent
// is resolved by the [Computer]. Start and End follow the element's
// direction.
type TextAlign uint8

const (
	// AlignStart: lines start at the inline start (the initial value).
	AlignStart TextAlign = iota
	// AlignEnd: lines end at the inline end.
	AlignEnd
	// AlignLeft, AlignRight, AlignCenter: physical alignment.
	AlignLeft
	AlignRight
	AlignCenter
	// AlignJustify: the free space is shared out between words.
	AlignJustify
	// AlignAuto: text-align-last only; see TextAlignLast.
	AlignAuto
)

// TextTransform is the CSS text-transform property as a set of bits;
// zero means none. Capitalize, Uppercase and Lowercase are exclusive;
// FullWidth and FullSizeKana combine with them.
type TextTransform uint8

const (
	// TransformNone: text as written.
	TransformNone TextTransform = 0
	// Capitalize: the first letter of each word in title case.
	Capitalize TextTransform = 1 << (iota - 1)
	// Uppercase and Lowercase, with the language's rules (Turkish i).
	Uppercase
	Lowercase
	// FullWidth: characters to their fullwidth forms.
	FullWidth
	// FullSizeKana: small kana to full size.
	FullSizeKana
)

// LineHeight is the CSS line-height property. The zero value is normal,
// whose used value comes from the first available font's ascent,
// descent and line gap.
type LineHeight struct {
	// Normal is set for normal. The zero LineHeight has Normal false and
	// both values zero, which layout also treats as normal.
	Normal bool
	// Number, when not zero, is a unitless multiplier of the font size,
	// inherited as a number.
	Number float32
	// Length is the computed CSS px for lengths and percentages (a
	// percentage is of the element's own font size).
	Length Unit
}

// VerticalAlignKind names a CSS vertical-align value.
type VerticalAlignKind uint8

const (
	// VABaseline: the box's baseline on the parent's baseline.
	VABaseline VerticalAlignKind = iota
	// VASub and VASuper: lowered or raised by the parent font's
	// subscript or superscript offset.
	VASub
	VASuper
	// VATextTop and VATextBottom: the box's top or bottom at the
	// parent's font's ascent or descent.
	VATextTop
	VATextBottom
	// VAMiddle: the box's middle at the parent's baseline plus half its
	// x-height.
	VAMiddle
	// VATop and VABottom: aligned with the line box's top or bottom.
	VATop
	VABottom
	// VALength: raised by Length (percentages are already of the
	// element's line-height).
	VALength
)

// VerticalAlign is the CSS vertical-align property for inline-level
// boxes.
type VerticalAlign struct {
	Kind VerticalAlignKind
	// Length is the raise in CSS px for VALength; positive is up.
	Length Unit
}

// TextDecoration is the text-decoration longhands.
type TextDecoration struct {
	Line TextDecorationLine
	// Style is solid, double, dotted or dashed; BorderAuto means wavy.
	Style BorderStyle
	Color Color
	// Thickness is auto (LengthAuto), from-font (LengthNormal) or a
	// length or percentage of 1em.
	Thickness Length
}

// TextDecorationLine is a set of decoration lines; zero is none.
type TextDecorationLine uint8

const (
	// Underline, Overline and LineThrough are the lines.
	Underline TextDecorationLine = 1 << iota
	Overline
	LineThrough
)

// BackgroundLayer is one layer of the background-* longhands.
type BackgroundLayer struct {
	// Image is the computed url() or gradient value tokens; nil for
	// none. The paint emitter resolves url() through the embedder's
	// image loader.
	Image []css.Value
	// Position is background-position x and y; percentages are of the
	// positioning area minus the image size.
	Position [2]Length
	// Size is background-size width and height (auto, or lengths);
	// Cover and Contain are the keywords.
	Size    [2]Length
	Cover   bool
	Contain bool
	RepeatX BackgroundRepeat
	RepeatY BackgroundRepeat
	// Attachment, Origin and Clip are the keywords' positions in their
	// grammars: attachment scroll, fixed, local; origin and clip
	// border-box, padding-box, content-box (and text for clip).
	Attachment uint8
	Origin     uint8
	Clip       uint8
}

// BackgroundRepeat is one axis of background-repeat.
type BackgroundRepeat uint8

const (
	// Repeat: tile.
	Repeat BackgroundRepeat = iota
	// NoRepeat: one image.
	NoRepeat
	// RepeatSpace: whole tiles with space between.
	RepeatSpace
	// RepeatRound: tiles scaled to fit a whole number.
	RepeatRound
)

// Outline is the outline-* longhands. Outlines never affect layout.
type Outline struct {
	Width  Unit // snapped like border widths; 0 when Style is none
	Style  BorderStyle
	Color  Color
	Offset Unit // outline-offset, may be negative
}

// Shadow is one box-shadow layer; all lengths CSS px.
type Shadow struct {
	X, Y, Blur, Spread Unit
	Color              Color
	Inset              bool
}

// ListStyle is the list-style-* longhands.
type ListStyle struct {
	// Type is the counter style name ("disc", "decimal", ...); "" for
	// none or when String is used.
	Type string
	// String is a string marker (list-style-type: "→ ").
	String string
	// Image is list-style-image's computed value; nil for none.
	Image    []css.Value
	Position ListStylePosition
}

// ListStylePosition is the CSS list-style-position property.
type ListStylePosition uint8

const (
	// ListOutside: the marker sits outside the principal box.
	ListOutside ListStylePosition = iota
	// ListInside: the marker is the first inline content.
	ListInside
)

// ContentItemKind names one part of the content property.
type ContentItemKind uint8

const (
	// ContentString: Text as is.
	ContentString ContentItemKind = iota
	// ContentAttr: the value of the attribute named Text.
	ContentAttr
	// ContentCounter: counter(Text, Style).
	ContentCounter
	// ContentCounters: counters(Text, Separator, Style).
	ContentCounters
	// ContentOpenQuote and the other quote kinds: from the quotes
	// property and the quote depth.
	ContentOpenQuote
	ContentCloseQuote
	ContentNoOpenQuote
	ContentNoCloseQuote
	// ContentImage: url() or a gradient, laid out as a replaced box.
	ContentImage
)

// ContentItem is one part of a pseudo-element's content property.
type ContentItem struct {
	Kind ContentItemKind
	// Text is the string, the attribute name, or the counter name.
	Text string
	// Separator is counters()'s separator; Style the counter style
	// ("" means decimal).
	Separator, Style string
	// Image is the value for ContentImage; nil otherwise.
	Image []css.Value
}
