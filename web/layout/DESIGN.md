# web/layout: API sketch

## Pick-up notes (paused 2026-12-09, Josh paused large feature work)

**Done.** The Go skeleton builds and vets on linux/amd64, darwin/arm64 and
windows/amd64, and is gofmt clean. It covers units and snapping
(`unit.go`), writing-mode hooks, typed `ComputedStyle` and `Computer` (the
cascade `ComputeFunc`), the `Node` input interface with `DirtySource` and
the `HTMLDocument` adapter, the box tree, fragments, `Tree` (config, limits,
invalidation, diagnostics), queries (hit test, caret, selection, IME,
scroll) and the `Paint` visitor seam. `doc.go` has the package doc the
documentation gate asks for: purpose, when to use it and when not, a quick
start, and the canonical "Boxes and fragments" and "CSS pixels, Units and
device pixels" sections. `Example_units` runs. Godoc was brought up to the
gate in doc.go, unit.go, writing.go, style.go, compute.go, node.go, box.go,
fragment.go and tree.go.

**Next.**
1. Godoc pass on `query.go` and `paint.go` (units, zero values and
   lifetime for every identifier), and a compile-only quick-start Example.
2. Rewrite sections 9 and 20 below for font/fontset. They still describe
   the deleted placeholder `web/layout/fonts` package and sysfont
   proposals that font/fontset and font/fontconfig now cover. Keep the
   sfnt, shape and linebreak proposals.
3. When sketch/font-match merges, import `font/fontset` and delete
   `internal/fontset` (a build placeholder with the same names). No
   signature changes.
4. Add the paint emitter (`web/layout/paint`) after displaylist is
   approved.
5. Push and send the final report.

**font/fontset names relied on** (from sketch/font-match, not pushed at
pause time): `Set`, `Set.Match`, `Set.TakeChanges`, `Set.Ready`,
`Set.SetFaces`, `Set.Update`, `Set.Close`, `NewSet(SetOptions{Library,
Fetch, Clock, Notify, Lang})`, `New(Options)`, `Library`, `List`,
`List.FirstAvailable(RunOptions)`, `List.Runs(text, RunOptions{Script,
Vertical, NoLoad})`, `Run{Start, End, Font *UsedFont, Missing, Pending}`,
`UsedFont` (Font with `ID() FontID`, Size, Scale, Metrics, SynthBold,
SynthSlant in degrees, Invisible, Features, Language), `Description`,
`ComputeDescription`, `RelativeWeight`, `Changes{Families, AllFamilies,
Generation}`, `Synthesis` as forbid-bits, and `SlantNormal`, `SlantItalic`,
`SlantOblique`. Adopted all eight changes the font sketch asked for:
`TextRun.Font` is a `*fontset.UsedFont`, `ComputedStyle.FontFeatures` was
dropped, and `Tree.FontsChanged` takes `fontset.Changes`.

**web/dom contract (confirmed).** web/dom stores computed styles
(`Element.Style`, `Document.UpdateStyle`), which run before `Tree.Layout`.
Layout computes pseudo-element styles with `c.Style(..., Options{PseudoElement,
Parent: e.Style()})` through `Node.PseudoStyle`, caching them until the
element's next `ChangeStyle`. `RenderData` holds the principal `*Box`; only
the Tree writes it (`Config.NoRenderData` covers a second Tree). Layout
walks `DirtyChildContent` paths, rebuilds boxes, then clears the content
bits. `UpdateStyleOptions.Changed` maps to `Tree.Invalidate(e, ChangeStyle)`.

**Open questions.** See section 24. The main ones: fixed-point `Unit` versus
float32 (recommend fixed point), the `Node` interface versus a concrete
`*dom.Node` (recommend the interface plus an adapter), what to do when the
budget runs out (recommend abort, keep the old tree, retry once), Stage 2
display types laid out as flow-root, and the HitTag and ChunkKey bit layout
shared with displaylist. Also new: displaylist's `SyntheticOblique` has no
angle, but `UsedFont.SynthSlant` does.

Status: **sketch for review**, 2026-12-08 9:30 PM CST. The Go files in this
directory and in `fonts/` hold the proposed types and signatures; every body
panics. Nothing may import the package until the sketch is approved.

Related sketches running at the same time: `web/dom` (branch
`sketch/web-dom`, the input tree), `image/gfx/displaylist` (branch
`sketch/displaylist`, the output) with the radui GPU renderer
(`sketch/gpu-renderer`), and `web/fetch` with `web/origin`
(`sketch/fetch-origin`, image and font loading). Names where they touch
are listed in section 19, and assumptions under Open questions.

## 1. Goals and non-goals

Josh: "Start simpler." Stage 1 is a static-page browser: block and inline
layout first, then floats and positioning.

Goals (Stage 1, in build order):

- **1a, normal flow.** Box tree generation with anonymous boxes, `display`
  (outer and inner types, `none`, `contents`, `list-item`), block formatting
  contexts with margin collapsing, inline formatting contexts with line boxes,
  inline-block and replaced elements (`img`, `canvas`, `iframe`, `video`,
  native form controls) as atomic inlines, `white-space`, `vertical-align`,
  `text-align`, `text-indent`, bidi reordering per line, `hyphens`,
  `word-break`, `overflow-wrap`, `line-break`, list markers and `::before` and
  `::after`, CSS font matching with per-grapheme fallback, overflow and scroll
  containers, hit testing, caret, selection and IME geometry, incremental
  relayout, limits.
- **1b, floats and positioning.** `float`, `clear`, `position: relative,
  absolute, fixed, sticky` (sticky as metadata for the compositor), `z-index`
  and stacking contexts.
- **1c, polish.** `text-overflow`, `::first-line`, `::first-letter`, quirks
  mode details beyond the ones in `Config.Quirks`.

Non-goals (Stage 2 or later):

- Flex, grid, tables, ruby, multi-column. Until Stage 2 they are laid out as
  `flow-root` blocks (inline variants as inline-block) with a
  `DiagUnsupported` diagnostic, so pages degrade to stacked blocks instead of
  disappearing. The hook: every formatting context is an internal
  `algorithm` (`layout(box, space) fragment`, `intrinsic(box) sizes`), so a
  flex or grid algorithm is a new implementation behind the same constraint
  space and fragment types.
- Vertical writing modes (hook in section 11), fragmentation (pagination,
  columns), `transform` layout effects (transforms are paint-only),
  `@container`, `contain` beyond the BFC rule, `content-visibility`,
  animations (the cascade's animation origin supplies values; layout just
  sees new styles).
- Parallel layout. The constraint-space and immutable-fragment design allows
  it later for independent BFC subtrees.

Targets, to be measured on the corpus in section 21: a first layout of a
3,000-element article page in under 50 ms on the CI machine, and an
incremental relayout after typing one character in under 2 ms.

## 2. Specifications

| Area | Spec |
|---|---|
| Box generation, normal flow, floats, positioning, line height | [CSS 2.2](https://www.w3.org/TR/CSS22/) chapters [8](https://www.w3.org/TR/CSS22/box.html), [9](https://www.w3.org/TR/CSS22/visuren.html), [10](https://www.w3.org/TR/CSS22/visudet.html), [Appendix E](https://www.w3.org/TR/CSS22/zindex.html) (paint order) |
| display, anonymous boxes, `contents` | [CSS Display 3](https://www.w3.org/TR/css-display-3/) |
| Margins, padding, box-sizing | [CSS Box Model 3](https://www.w3.org/TR/css-box-3/), [CSS Box Sizing 3](https://www.w3.org/TR/css-sizing-3/) (intrinsic sizes, `fit-content`, `aspect-ratio` from [Sizing 4](https://www.w3.org/TR/css-sizing-4/)) |
| Line boxes, `vertical-align`, `line-height` | [CSS Inline 3](https://www.w3.org/TR/css-inline-3/) |
| White space, line breaking, alignment, `hyphens` | [CSS Text 3](https://www.w3.org/TR/css-text-3/) (and `text-wrap-mode` and `white-space-collapse` from [Text 4](https://www.w3.org/TR/css-text-4/)) |
| Decorations | [CSS Text Decoration 3](https://www.w3.org/TR/css-text-decor-3/) |
| Bidi, `direction`, `unicode-bidi`, writing modes | [CSS Writing Modes 3](https://www.w3.org/TR/css-writing-modes-3/) section 2, [UAX #9](https://www.unicode.org/reports/tr9/) |
| Font matching, `@font-face`, fallback | [CSS Fonts 4](https://www.w3.org/TR/css-fonts-4/) sections 4 and 5 |
| Overflow, scroll containers | [CSS Overflow 3](https://www.w3.org/TR/css-overflow-3/) |
| Positioning (1b) | [CSS Position 3](https://www.w3.org/TR/css-position-3/) |
| Units, computed values, border-width snapping | [CSS Values 4](https://www.w3.org/TR/css-values-4/) |
| Replaced elements, `object-fit` | [CSS Images 3](https://www.w3.org/TR/css-images-3/) section 4 and 5, [HTML Rendering](https://html.spec.whatwg.org/multipage/rendering.html) |
| Lists, markers, counters | [CSS Lists 3](https://www.w3.org/TR/css-lists-3/) |
| Generated content | [CSS Generated Content 3](https://www.w3.org/TR/css-content-3/) (strings, `attr()`, counters, quotes, images) |
| Geometry queries | [CSSOM View](https://www.w3.org/TR/cssom-view-1/) (client rects, `caretPositionFromPoint`, scrolling), [CSSOM resolved values](https://www.w3.org/TR/cssom-1/#resolved-values) |
| Segmentation, breaking, scripts | [UAX #29](https://www.unicode.org/reports/tr29/), [UAX #14](https://www.unicode.org/reports/tr14/), [UAX #24](https://www.unicode.org/reports/tr24/) |

## 3. Packages and imports

| Package | Holds | Imports (radlib) |
|---|---|---|
| `web/layout` | units, `ComputedStyle` and `Computer`, the `Node` input interface and an HTML adapter, box tree, layout algorithms, fragments, queries, the paint-order walker | `web/css`, `web/css/cascade`, `web/html` (adapter only), `web/layout/fonts`, `font/shape`, `font/sfnt`, `unicode/bidi`, `unicode/linebreak`, `unicode/segment`, `unicode/width`, `text/hyphen` |
| `web/layout/fonts` | CSS font matching, `@font-face` faces, per-grapheme fallback, face loading | `font/sfnt`, `font/shape`, `font/sysfont`, `font/woff`, `unicode/segment`, `unicode/width`, `web/css` |
| `web/layout/paint` (not in this sketch's Go files) | the emitter: `Tree.Paint` visitor that records `displaylist` commands | `web/layout`, `image/gfx`, `image/gfx/displaylist` |
| `web/layout/internal/...` | inline items, line breaker, BFC, float exclusions, WPT harness | as above |

No radui import, no cgo, no web/fetch import: images and fonts arrive through
interfaces (`Replaced`, `fonts.Config.Load`). The paint emitter is described
here (section 13) but its Go file waits for the displaylist sketch to be
approved, because nothing may import an unapproved package; until then
`Tree.Paint` with `PaintVisitor` is the whole seam.

## 4. Data model

```
web/dom (or web/html) ──Node──┐        cascade.Style (Computer hook)
                              v                │
                         Box tree  <── ComputedStyle (typed, per box)
                              │
             constraint space │  per-box cache: space -> []*Fragment
                              v
                   Fragment tree (immutable, shared across passes)
                              │ Tree.Paint (Appendix E order)
                              v
              web/layout/paint ──> displaylist.Transaction ──> GPU | Replay
```

- **Node** (`node.go`): what layout reads of the document. Methods use DOM
  names (`ParentNode`, `FirstChildNode`, `NextSiblingNode`, `NodeID`) so one
  type can implement both `layout.Node` and `selector.Element`. It includes
  web/dom's `RenderData` slot, where the Tree stores the node's principal
  `*Box`. `HTMLDocument` adapts a web/html tree plus `StyleDocument`'s map for
  tests and static pages.
- **ComputedStyle** (`style.go`): typed fields, no string maps: `Display`
  (outer, inner, list-item, box), `Length` (auto, fixed, percent, linear
  calc, non-linear `*css.Math`, keywords), enums for every text property,
  `fonts.Description` for the font. Built once per style change by
  `Computer.Style`; immutable and shared (anonymous boxes share an inherited
  style). `Diff` classifies changes into none, paint, layout and rebuild.
- **Box** (`box.go`): the CSS box tree. Kinds: viewport, block, inline-block,
  inline, text, replaced, line break, marker. Navigation pointers,
  continuation for inline boxes split by blocks, dirty bits, layout cache.
- **Constraint space** (internal, in `box.go` for review): available size,
  percentage basis, definiteness, BFC offset if known, the incoming margin
  strut, the float exclusion version, writing mode and direction. It is the
  cache key.
- **Fragment** (`fragment.go`): physical geometry in Units: offset in the
  parent, border-box size, border and padding, baselines, ink and scrollable
  overflow, children. Kinds: box, line, text. Text fragments carry a
  `TextRun` (face, size, synthesis, glyph IDs with pen positions, bidi level,
  range in the IFC text). Replaced fragments carry `ReplacedPaint` (handle,
  content and destination rects). Scroll containers carry `ScrollInfo`.
- **Tree** (`tree.go`): owns all of the above for one document; `Layout`,
  `Invalidate`, queries (`query.go`), `Paint` (`paint.go`).

## 5. Style: the ComputeFunc split

`cascade` leaves computed values to a `ComputeFunc` (`func(s *Style, name
string, v []css.Value) []css.Value`), called once per non-inherited value and
cached in the `Style`; it must be safe for concurrent use. Layout supplies it
through `Computer.Func()`, built from an `Env` (viewport, device scale, font
set, default and minimum font sizes, dark mode). It computes everything that
needs fonts, the viewport or the device but not a box:

- `font-size` (keywords with `medium` = 16px, or 13px for a monospace-only
  family list, as browsers do; `larger` and `smaller`; em and % of the
  parent; rem of the root; minimum font size);
- every other length: em, rem, ex, ch, cap, ic, lh, rlh against the
  element's own font (ex, ch, cap and ic through `fonts.Set.Match(...).Primary`
  metrics), viewport units against `Env.Viewport`, absolute units to px, and
  math functions with all lengths resolved, keeping a percentage part;
- border, outline and column-rule widths: keywords to 1, 3 and 5 px, then
  `Snapping.BorderWidth` (CSS Values 4: floor to whole device pixels, at
  least one), and 0 when the style is none or hidden;
- colours to absolute colours, keeping `currentcolor`;
- `font-weight` bolder and lighter, `text-align: match-parent`,
  `line-height` lengths, the overflow axis pairing.

Used values stay for layout: percentages of the containing block, `auto`
sizes and margins, `line-height: normal`, `fit-content`, anything that needs
a box. `Tree.ResolvedValue` reports them for `getComputedStyle` (CSSOM
resolved values: used px for width, height, margins, padding, insets,
line-height when the element has a box).

`Computer.Style(s, parent)` then reads each typed property once with
`s.Value` and builds the `ComputedStyle`. Values the cascade accepted but
layout cannot use become initial (CSS "invalid at computed-value time") and
are reported by name.

An `Env` is fixed per Computer. A viewport resize, zoom or device-scale
change needs a new Computer and a restyle. Stage 1 restyles the whole
document then (see Open question 10).

Pseudo-elements: web/dom leaves them to layout ("layout calls c.Style with
the element's style as parent"). `Node.PseudoStyle(name)` is where the
adapter does that; the Tree caches the result on the generated box and drops
it on the element's `ChangeStyle`.

## 6. Box tree generation

Walk the DOM from the document root (CSS Display 3, CSS 2 9.2):

- Elements without a style (`Node.Style() == nil`) or with `display: none`
  generate nothing: content that was not styled is never shown.
- `display: contents` generates no box; its children and its `::before`
  and `::after` boxes are attached to the parent. On replaced elements, form
  controls and the other elements of CSS Display 3 Appendix B it computes to
  `none`.
- Block-level elements make `BoxBlock`; `inline` makes `BoxInline`;
  `inline-block` and `inline-flow-root` make `BoxInlineBlock`; replaced
  elements make `BoxReplaced` (block-level or atomic inline by outer
  display); `<br>` makes `BoxLineBreak`; `list-item` adds a `BoxMarker`
  (outside markers are placed against the first line box or the block start;
  inside markers are the first inline child).
- Text nodes make `BoxText` after white-space Phase I (CSS Text 3 4.1.1:
  collapsible spaces and tabs collapse, segment breaks become spaces or are
  removed by the segment-break transformation rules) and `text-transform`
  (by the node's `Lang`, so Turkish dotted i works). Text that collapses to
  nothing between block-level siblings generates no box.
- Anonymous boxes: runs of inline-level children of a block container that
  also has block-level children are wrapped in anonymous blocks (CSS 2
  9.2.1.1); a block-level box inside an inline splits the inline into parts
  linked by `Continuation`, with the inline content before and after wrapped
  in anonymous blocks (the CSS 2 model; Blink's "block-in-inline" gives the
  same geometry). Anonymous boxes inherit from their parent's style with
  non-inherited properties initial.
- Stage 2 display types are laid out as `flow-root` (inline variants as
  inline-block) with a diagnostic; table-internal boxes become blocks.
- Root and body propagation (CSS Overflow 3 3.5, CSS Backgrounds 3 2.11.2):
  the root's `overflow` (or body's, in HTML, when the root's is visible)
  goes to the viewport; the root's or body's background paints the canvas.
- Replaced elements: an `img` in state `ReplacedBroken` with non-empty `alt`
  is laid out as an inline box holding the alt text (`ReplacedPaint.AltText`);
  without alt it is an empty box of its specified size. A loading image uses
  its `width`, `height` and `aspect-ratio` (HTML maps the attributes to
  presentational hints and `aspect-ratio: auto w / h`), else 0×0.
- Generated content: strings, `attr()`, `counter()` and `counters()` with
  the predefined counter styles (disc, circle, square, decimal,
  decimal-leading-zero, lower/upper-alpha, lower/upper-roman, lower-greek,
  none), quotes, and `url()` images as replaced boxes. `@counter-style` is
  Stage 2.

Depth and box count are bounded while building (section 18).

## 7. Block formatting context

The algorithm follows LayoutNG's shape, which is the CSS 2 chapter 8 to 10
model with the bookkeeping made explicit:

- A block lays out children top to bottom in its constraint space.
  `width: auto` blocks stretch to the available inline size minus margins;
  `auto` margins center; over-constrained margins follow CSS 2 10.3.3
  (the end margin is ignored, by direction).
- **Margin collapsing** (CSS 2 8.3.1) uses a margin strut: the largest
  positive and the most negative adjoining margin, summed when resolved.
  The strut passes into a child's constraint space and comes back out of its
  result, so collapsing through empty blocks, parent and first child, and
  last child and parent all work without special cases. Boxes that establish
  a BFC, have padding or border, or clearance stop it. Quirks mode applies
  the HTML body and table-cell margin quirks (strut flag).
- **BFC offset.** A block does not know its position in the BFC until its
  first margin is resolved (the strut ends). Floats inside it need that
  position, so, like LayoutNG, layout runs with the offset unknown and, if a
  float or clearance meets the unresolved offset, lays the block out once
  more with it known. The second pass is the bound: a third would be a bug,
  counted against MaxSteps.
- **Heights.** `height: auto` is the content height (CSS 2 10.6.3). A
  percentage height needs a definite containing block height (CSS 2 10.5;
  quirks mode walks up to the nearest ancestor with one); otherwise it is
  `auto`. `min-` and `max-` clamp after `box-sizing`.
- **Intrinsic sizes** (CSS Sizing 3) for shrink-to-fit (inline-block,
  floats, absolute positioning): min-content is the IFC broken at every
  opportunity, max-content never broken; cached per box and invalidated by
  `needsIntrinsic`.
- **Replaced elements** size by CSS 2 10.3.2 and 10.6.2 with CSS Images 3's
  natural sizes and `aspect-ratio`; `object-fit` and `object-position` give
  `ReplacedPaint.Dest`.

## 8. Inline formatting context

One IFC per block container whose children are inline-level. It is the
largest part of the work and follows Blink's NGInlineNode design, built only
on radlib text packages.

**Text content.** The IFC flattens its inline content into one UTF-8 string
plus an item list: text items (ranges of the string with their `BoxText`),
open and close items for inline boxes, U+FFFC for each atomic inline and
inline float or out-of-flow placeholder, `\n` for `<br>` and preserved
newlines, and bidi control characters for `unicode-bidi` (embed: LRE/RLE
... PDF; isolate: LRI/RLI ... PDI; bidi-override: LRO/RLO ... PDF;
isolate-override: FSI-style isolate plus override; plaintext: FSI ... PDI).
An offset map records how each DOM text offset (UTF-16) maps into the
string, through collapsed spaces and transforms, for every position query.
WTF-8 lone surrogates become U+FFFD and count as one UTF-16 unit.

**Bidi.** `bidi.Resolve(text, dir)` once per IFC, with `dir` from the
block's `direction` (`Auto` for `unicode-bidi: plaintext`). Forced breaks are
`\n`, so each is a UAX #9 paragraph end, as in Blink. Per line,
`Result.VisualRuns(start, end)` gives the visual order (rules L1 and L2,
trailing whitespace reset). An inline box split by reordering gets one
fragment per visual piece, with start and end decorations on the logically
first and last pieces (CSS Writing Modes 3 2.4), checked with WPT
`css/CSS2/bidi-text`. Mirroring is done by font/shape for RTL runs.

**Itemization.** The string is split into shaping runs where any of these
change: the face (`fonts.List.Runs`, per grapheme cluster), the script
(`shape.ScriptOf`, with Common and Inherited taking their neighbours' script
per UAX #24), the bidi level, the inline box style that affects shaping
(font, `letter-spacing`, `font-feature-settings` and `font-variant-*` as
`shape.Feature`s, `font-kerning`), and the `MaxShapeBytes` cap.

**Shaping.** `shape.Shape(face.Shaper(), runes, &shape.Options{Direction,
Script, Language, Features, PreContext, PostContext})`. Glyph advances are
font units (int32); a run's width is `sum(advances) * size / unitsPerEm`
computed in int64 and rounded once to Units, and each glyph's pen x is the
same expression over its prefix, so long runs do not drift. `letter-spacing`
adds after each grapheme cluster (not at the end of the line, per CSS Text 3
8.2); `word-spacing` after each word separator.

font/shape has no unsafe-to-break flag (PLAN gap row). So a line break
inside a shaping run re-shapes the words on both sides of the break when the
break is not after a space (CJK, hyphenation, break-all, overflow-wrap,
Arabic joining across a break). Breaks after spaces reuse the run's glyphs.
Section 20 proposes the flag as an add-only change, which removes most
re-shaping.

**Break opportunities** come from `linebreak.NewBreaker(text)` (UAX #14
defaults), then CSS tailoring in layout until the add-only linebreak options
of section 20 exist:

- `white-space` / `text-wrap-mode: nowrap`: no soft opportunities inside the
  inline box's text (the nearest common ancestor rule of CSS Text 3 5.1 for
  boundaries between boxes);
- atomic inlines: an opportunity before and after each one, even next to
  U+00A0 (CSS Text 3 5.1 "for Web-compatibility"), instead of UAX #14's CB
  rule;
- `word-break: break-all` adds opportunities between grapheme clusters of
  letters and numbers (`linebreak.Class` in AL, NU, SA, ID families);
  `keep-all` removes them between letters of CJK and Hangul
  (CSS Text 3 5.2);
- `line-break`: the linebreak package is CSS `strict` for CJ; `normal` and
  `loose` re-allow breaks before small kana and iteration marks, `anywhere`
  allows breaks between every grapheme (CSS Text 3 5.3);
- `overflow-wrap: break-word` and `anywhere`: when a word does not fit, break
  at grapheme boundaries (`segment.Graphemes`); `anywhere` also counts those
  for min-content (CSS Text 3 5.5);
- `hyphens: manual` breaks at U+00AD (and shows the hyphenate character);
  `auto` also asks `Config.Hyphenator(lang)` for the word's
  `hyphen.Dict.Hyphenate` breaks, using only `Break.Standard()` breaks in
  Stage 1. The hyphen is `hyphenate-character` (auto: U+2010 if the face has
  it, else `-`), shaped and appended to the line's last run (`FragHyphen`).
- `<wbr>` is a ZWSP opportunity; `white-space: break-spaces` allows breaks
  after every preserved space.

**Line breaking** is greedy (first fit), as browsers do for `text-wrap:
wrap`; `text-wrap: balance` and `pretty` are Stage 2 (they parse and act as
wrap). Each line's available width is the content box minus `text-indent`
(first line, or each line with `each-line`) minus float intrusions (1b).
Atomic inlines are laid out (shrink-to-fit) before breaking and enter as
fixed-width items with their margins. Phase II white-space processing (CSS
Text 3 4.1.2): collapsible spaces at the start of a line are removed, at the
end they hang (do not count for fit or alignment); preserved spaces hang
with `pre-wrap`; tabs advance to the next `tab-size` stop.

**Line box construction** (CSS Inline 3, CSS 2 10.8):

- The root inline box has a strut: the block's first available font
  (`fonts.List.Primary`) at its `font-size` and `line-height`.
- Each inline box's layout bounds are its font's ascent plus descent with
  half-leading `(line-height - (A + D)) / 2` added on each side;
  `line-height: normal` uses the font's ascent, descent and line gap.
  Atomic inlines use their margin box, their baseline being their last line
  box's baseline, or the bottom margin edge when they have none or have
  `overflow` other than visible.
- `vertical-align`: baseline, sub and super (the font's OS/2 offsets when
  sfnt exposes them, else ±1/3 em as Blink uses), text-top, text-bottom,
  middle (baseline plus half the parent's x-height), lengths and
  percentages of `line-height`; `top` and `bottom` are placed after the rest
  of the line is sized. The line height is the span from the highest to the
  lowest layout bound.
- Empty lines (no text, no preserved white space, no inline boxes with
  margin, padding or border, no atomic inlines) are zero height (CSS 2 9.4.2),
  and in quirks mode lines with only empty inline boxes get no strut.
- `text-align` start, end, left, right and center shift the line in the
  available width; `justify` (and `text-align-last`) distributes the free
  space over word separators (`text-justify: auto` acts as `inter-word` in
  Stage 1; `inter-character` for CJK is Stage 2). Justify skips lines that
  end with a forced break and the last line, per `text-align-last: auto`.
- Glyph runs are then placed into `FragText` fragments in visual order, and
  inline boxes into `FragBox` parts with `FragFirst` and `FragLast` on the
  pieces that carry start and end decorations.
- `text-decoration` thickness and position come from font metrics; their
  ink is added to the fragment's ink overflow.

## 9. Fonts

`web/layout/fonts` (Go files in `fonts/`) does CSS font selection.

- **Set.** System faces (`sysfont.Scan` results, given by the embedder) plus
  `@font-face` faces (`ParseFontFace` from `cascade.Cascade.AtRules("font-face")`,
  then `AddFace`). Faces load lazily: a system face's file is read and parsed
  (`sfnt.Parse` or `sfnt.ParseCollection(...).Font(i)`, then
  `shape.NewFont`) the first time a run needs it; a web font is fetched
  through `Config.Load` (web/fetch, destination font, mode cors, credentials
  same-origin, CSS Fonts 4 4.9), decoded with `woff.Decode(b, MaxFontBytes)`
  when `woff.IsWOFF`, and parsed. A face that fails is marked failed and
  matching moves on (fail closed: never a half-parsed face). `OnLoad` reports
  completion; the browser posts a task that calls `Tree.FontsChanged`.
- **Matching** (`Set.Match`, CSS Fonts 4 5.2): per family, among that
  family's faces, narrow by `font-stretch`, then `font-style`, then
  `font-weight`, each by the spec's nearest-value rules over descriptor
  ranges. Generic families expand through `Config.Generic` (default tables
  per platform, section 20). `font-display` block, swap, fallback and
  optional periods drive `Run.Pending` (text space reserved, not painted)
  with timers owned by the Set (3 s block period, 100 ms for fallback).
- **Per-grapheme fallback** (`List.Runs`, CSS Fonts 4 5.3 cluster matching):
  for each extended grapheme cluster, the first face in the list, then the
  fallback families for the cluster's script and the element's language,
  that covers all code points except default ignorables, variation
  selectors and ZWJ. Emoji-presentation clusters (`width.EmojiPresentation`,
  VS16, `font-variant-emoji: emoji`) try the emoji generic first. A cluster
  nobody covers uses the primary face (.notdef). `unicode-range` limits
  which clusters a web face may take.
- **Synthesis.** Synthetic bold when the matched face is 500 or lighter and
  600 or heavier is wanted; synthetic oblique when no italic or oblique face
  exists; both only if `font-synthesis` allows. They map to displaylist's
  `SyntheticBold` and `SyntheticOblique`.
- **Metrics** (`Face.Metrics`): ascent, descent, line gap (sfnt's OS/2 typo
  or hhea choice), x-height, cap height, ch and ic advances with CSS Values 4
  fallbacks, decoration metrics, with `@font-face` overrides applied.

Variable fonts: font/sfnt reads the default instance only, so a variable web
font renders at its default weight with synthetic bold where allowed. This is
a visible Stage 1 gap (section 23).

## 10. Floats and positioning (Stage 1b)

- **Floats** (CSS 2 9.5): an exclusion space per BFC with shelves (as
  LayoutNG), versioned so constraint spaces can name it. Floats are placed
  at their BFC offset by the CSS 2 9.5.1 rules; line boxes ask the exclusion
  space for the available inline range at their block offset and height,
  moving down when an atomic inline or word does not fit. `clear` adds
  clearance (CSS 2 9.5.2) computed against the margin strut. BFC roots
  avoid floats (CSS 2 9.5 last paragraph). `MaxFloats` caps placement work.
- **Relative** positioning offsets the fragment at fragment-building time
  (no effect on siblings). **Absolute** boxes are laid out after their
  containing block (nearest positioned ancestor's padding box, or the
  initial containing block) is sized, with static positions recorded from
  placeholders in the flow (CSS 2 10.3.7 and 10.6.4, CSS Position 3).
  **Fixed** uses the viewport and gets `FragOutOfFlow`; the emitter puts it
  in a non-scrolling layer. **Sticky** is laid out as relative with its
  constraint rectangle exported with the scroll metadata, so the compositor
  applies the offset while scrolling (the displaylist property route); no
  relayout on scroll.
- **Stacking contexts** and `z-index` drive `Tree.Paint` ordering (Appendix
  E): root, positioned with z-index not auto, opacity below 1, transform,
  filter, `isolation: isolate`, `mix-blend-mode`, fixed and sticky.

## 11. Writing modes (hook only)

Stage 1 implements `horizontal-tb`. The algorithms are written in logical
terms (`LogicalSize`, `LogicalOffset`, inline and block axes); constraint
spaces carry `WritingMode` and `Direction`; only fragment building converts
with `WritingMode.Physical`. An element with a vertical writing mode is laid
out as `horizontal-tb` with a `DiagUnsupported` diagnostic. Adding vertical
modes later means implementing `Physical` for them, orthogonal flows
(the available-size rules of CSS Writing Modes 3 7.3), vertical shaping
(`shape.Options.Direction` TTB, `vert` features) and `text-orientation`,
not changing the BFC or IFC code. `direction: rtl` is Stage 1.

## 12. Overflow and scroll containers

- `overflow: hidden, scroll, auto` make a scroll container; `clip` clips
  without one; `visible` neither. Computed values are already paired
  (section 5).
- Scrollable overflow (CSS Overflow 3 2.2) is the union of the padding box,
  in-flow children's margin boxes, line boxes and positioned descendants,
  plus end padding; ink overflow is separate and only bounds damage.
- Scrollbars: `Config.ScrollbarWidth` is 0 for overlay scrollbars (radui's
  style; macOS's default); a positive width takes space from the
  scrollport's end edges, and `scrollbar-gutter` reserves it.
- `ScrollInfo` per scroll container: client (scrollport) rect, content rect,
  min and max offsets (negative x in RTL), user-scrollable axes, gutters.
  `Tree.ScrollContainers` lists them for the shell; the paint emitter builds
  a displaylist layer with `Scroll` for each and binds its offset to a
  property, so scrolling is a property update with no relayout or re-record.
- Scroll offsets are state on the Tree (`SetScrollOffset`, clamped and
  snapped to device pixels), survive relayout, and are re-clamped when the
  scrollable area shrinks. Scroll anchoring and snapping are Stage 2.

## 13. Paint seam and the display list

`Tree.Paint(v PaintVisitor, opt)` walks fragments in CSS 2 Appendix E order
and calls the visitor with stacking contexts, scroll containers, clips and
`(fragment, phase, origin)` items. It records nothing itself, so the oracle
and the GPU paths share one ordering. `PaintOptions.Dirty` limits the walk to
fragments whose ink overflow meets a rect.

The emitter `web/layout/paint` (lands with displaylist D1; signature
proposal):

```go
// Build records the tree into tx: one Picture per layer (root, scroll
// containers, fixed boxes, stacking contexts with effects), chunks keyed
// NodeID<<4 | phase, resources added to st.
func Build(t *layout.Tree, st *displaylist.Store, prev *State, opt Options) (*displaylist.Transaction, *State, error)
```

| Layout | displaylist |
|---|---|
| `PhaseBackground` | `FillRect` / `FillRRect` with `Paint` (colour, gradient, `ImagePaint` with repeat and spacing for `background-repeat`), `DrawBoxShadow`, `DrawBorder` (`Border{Outer RRect, Widths, Colors, Styles}`) |
| `PhaseText` | `DrawGlyphs(GlyphRun{Font, Size, Glyphs, Color, Flags})`; `Font` from `Store.AddFont(face.Data())`, cached per `fonts.FaceID`; glyph X and Y from `Unit.Float()`; decorations as `FillRect` (dotted, dashed, wavy as paths) |
| `PhaseReplaced` | `ClipRect(Content)` then `DrawImage(ImageID, src, Dest, Sampling)`; `Sampling` from `image-rendering` |
| `PhaseSelection`, `PhaseCaret` | `FillRect` |
| `PhaseOutline` | `DrawBorder` outside the border box by `outline-offset` |
| `EnterClip` | `ClipRect` or `ClipRRect` (border-radius) |
| `EnterScroll` | a child `Layer` with `Scroll` and a scroll property |
| `EnterStackingContext` with opacity, blend, filter | `PushLayer(LayerParams)`, or a `Layer` when composited |
| every hit-testable fragment | `HitRegion(HitTag(NodeID) | part<<48, rrect)`; none for `pointer-events: none` and `visibility: hidden` |

Snapping happens here with `Snapping` (section 16). The displaylist's
float32 rule (coordinates relative to the layer, tiles of at most 16,384 px)
is the emitter's job: layout coordinates are absolute Units.

## 14. Hit testing, caret, selection and IME

- `HitTest(p)` walks fragments in reverse paint order with clips, scroll
  offsets, `visibility` and `pointer-events`, and returns node, element,
  part, local point and the nearest caret `Position`. displaylist
  `Scene.HitTest` answers "which node" off the main thread; a test asserts
  both agree on random points of the WPT corpus.
- `Position` is a DOM position: node plus offset in UTF-16 code units for
  text (web/dom's unit) or child index, plus `Affinity` for the end-of-line
  and start-of-next-line ambiguity. The IFC offset map converts.
- `CaretRect`, `SelectionRects` (per line, per visual stretch for bidi),
  `RangeRects` (Range.getClientRects), `WordAt` (UAX #29 words for double
  click), `MoveCaret` (visual left and right by grapheme, up and down with a
  goal x, line start and end, word moves).
- `TextInputAt(pos, anchor)` returns the caret rect in viewport coordinates
  and up to 4 KiB of surrounding text with byte offsets: exactly what
  radui's `window.TextInputSpec` needs (PLAN IME row: "caret rect from
  layout, surrounding text"). The shell converts to window pixels.
- `ClientRects` and `BoundingRect` implement getClientRects and
  getBoundingClientRect.

## 15. Incremental relayout

- **Inputs.** Style changes arrive from web/dom's `UpdateStyleOptions.Changed`
  callback as `Invalidate(n, ChangeStyle)`; the Tree recomputes the
  `ComputedStyle` and `Diff` decides: paint only (`needsPaint`), relayout
  (`needsLayout`, plus `needsIntrinsic` when a property that feeds intrinsic
  sizes changed, plus `needsShaping` for font and text properties) or
  rebuild (`needsRebuild` on the parent). Content changes come from web/dom's
  `DirtyContent` and `DirtyChildContent` bits: when the document implements
  `DirtySource`, `Layout` walks those paths itself and clears them with
  `ClearDirty`, so the embedder does not report each mutation. Replaced
  content and attributes layout reads are reported with `ChangeReplaced` and
  `ChangeAttr`; fonts with `FontsChanged`.
- **Propagation.** Setting a layout bit sets `childNeedsLayout` on ancestors
  up to the nearest layout boundary (a box whose size cannot depend on its
  content: fixed width and height, overflow not visible, no percentage of an
  indefinite size).
- **Cache.** Each box keeps its last constraint space and fragments. A clean
  box laid out with an equal space returns its old fragments (pointer
  reuse); a box whose space differs only in BFC offset, with no floats
  involved, re-offsets without re-laying its subtree. Intrinsic sizes are
  cached separately. IFCs keep their text content, bidi result and shaped
  runs; a text change re-runs Phase I, bidi and shaping for that IFC only.
- **Atomicity.** A pass builds new fragments and swaps the root only on
  success; an error leaves the old tree and the dirty bits, so queries stay
  consistent.

## 16. Units and pixel snapping

**Decision: fixed point, `Unit` = int32 CSS px × 64 (26.6).**

- Determinism. Go permits fusing `x*y + z` into one FMA, and the arm64
  compiler does it while amd64 by default does not, so float layout can
  differ between darwin/arm64 and linux/amd64 by a rounding step. Reftests,
  geometry goldens and the constraint-space cache (exact equality) all need
  bit-identical results on both first-class platforms. Integers are exact.
- Exactness. Margin collapsing compares and sums margins, line breaking sums
  thousands of advances, centring halves odd sizes: with integers these do
  not drift. float32's 24-bit mantissa loses 1/64 px precision past
  2^18 px (262,144 px, a long page).
- Compatibility. Blink's `LayoutUnit` is also 1/64 px, so geometry dumped
  from Chrome compares exactly in most cases.
- Range. ±33.5 million px, saturating (Blink also saturates). Percentages
  and font-unit scaling use `MulDiv` in int64; real-number CSS values
  (line-height numbers) use `Scale`.
- Cost: conversions at the edges (font units in, `float64` out to the
  display list). That is cheap and local.

**Snapping rules** (`Snapping`, applied by the paint emitter, never inside
layout except border widths):

1. Box edges (backgrounds, borders, image destinations, clips): each edge
   rounded to the nearest device pixel independently, so adjacent boxes
   neither gap nor overlap at 1.5×; a non-empty box keeps at least one
   device pixel.
2. Border, outline and column-rule widths: snapped at computed-value time
   (CSS Values 4): `floor(w × scale)` device pixels, at least 1 when w > 0.
   So the Computer needs the device scale.
3. Text: baseline y rounded to a whole device pixel; glyph x kept
   fractional and rounded by the display list to a quarter device pixel
   (radui's rule, `displaylist.RasterizeGlyph`).
4. Scroll offsets: whole device pixels (keeps radui scroll-blit possible and
   text on one subpixel phase).
5. Caret: x rounded to a device pixel, width at least one device pixel.
6. Layout itself is device-independent apart from rule 2: the same page at
   1× and 2× has the same CSS-px geometry except where border widths
   differ.

## 17. Concurrency and ownership

- `Tree`: one goroutine at a time (niton's renderer main thread). The
  document must not change during `Layout` or a query; changes between
  calls are reported (or picked up through `DirtySource`).
- `Box`: owned by the Tree, readable only on the layout goroutine.
- `Fragment`, `TextRun`, `ScrollInfo` values returned in fragments:
  immutable and shared between passes; any goroutine may read a root it was
  handed (the paint emitter may run on another goroutine while the next
  layout runs). Callers must not modify them.
- `ComputedStyle`: immutable, shareable.
- `Computer`: immutable, safe for concurrent use (the cascade requires it).
- `fonts.Set`, `List`, `Face`: safe for concurrent use; faces load once
  (sync.Once per face); web font loads run on goroutines the Set starts, at
  most `MaxLoads` at a time; `OnLoad` runs on such a goroutine.
- `Replaced` implementations are called only on the layout goroutine.
- The `RenderData` slot on DOM nodes is written only by the Tree.

## 18. Limits for untrusted pages

Zero values mean defaults; nothing means unlimited (fail closed).

| Limit | Default | When exceeded |
|---|---|---|
| `MaxDepth` (boxes, anonymous included) | 1,024 (web/dom caps elements at 512) | deeper boxes and subtrees dropped, diagnostic |
| `MaxBoxes` | 3,000,000 (web/dom allows 2,097,152 nodes) | later boxes dropped, diagnostic |
| `MaxLines` per IFC | 100,000 | rest of the IFC dropped |
| `MaxTotalLines` | 2,000,000 | rest dropped |
| `MaxFloats` per BFC | 10,000 | later floats laid out as `float: none` |
| `MaxTextBytes` per IFC | 16 MiB | rest of the text dropped |
| `MaxShapeBytes` per shaping call | 64 KiB | run split at a word (else grapheme) boundary |
| `MaxSteps` per pass | 50,000,000 | pass aborted with `*LimitError`, previous tree kept |
| context deadline | caller's (niton: 2 s suggested) | same, `LimitError{Limit: "deadline"}` |
| fonts: `MaxFontBytes`, `MaxFaces`, `MaxLoads` | 32 MiB, 1,000, 6 | font fails, face ignored, loads queue |

Other guards: lengths saturate instead of overflowing; `Length.Math` is
evaluated with css's own math limits; the BFC second pass is bounded at one;
recursion depth is bounded by `MaxDepth`; the context is checked every 4,096
steps. A step is one box laid out, one line broken or 64 glyphs shaped. The
defaults are guesses to be set from the corpus measurements (Open question 4).

## 19. Plugging into radlib (real APIs)

| Package | What layout uses |
|---|---|
| `web/css/cascade` | `Cascade.Compute` (`ComputeFunc`), `Style.Value`, `Style.Parent`, `Cascade.Style` with `Options{PseudoElement, Parent}` for pseudo-elements, `Cascade.AtRules("font-face")`, `StyleDocument` (adapter), `UserAgentSheets`, `DocumentSheets` (tests) |
| `web/css` | `Value`, `Token` (`Dimension`, `Percentage`, `Unit`, `Num`), `ParseMath`, `Math.Eval(&MathEnv{Percent, Length})`, `ParseColor` and `ColorValue.Resolve(&ColorContext{...})`, `Color` |
| `web/html` | `Node` tree and `Attrib` (adapter, tests) |
| `font/sysfont` | `Scan`, `Dirs`, `Font{Path, Index, sfnt.Info}`, `SansSerif`, `Monospace`, `Families` (fonts.Set input) |
| `font/sfnt` | `Parse`, `ParseCollection`, `Font.GlyphIndex` (coverage), `Metrics` (Ascent, Descent, LineGap, CapHeight, XHeight), `Style` (Weight, Italic, ItalicAngle), `UnitsPerEm`, `GlyphAdvance` |
| `font/woff` | `IsWOFF`, `Decode(b, maxSize)` |
| `font/shape` | `NewFont(*sfnt.Font)`, `Shape(f, runes, *Options{Direction, Script, Language, Features, PreContext, PostContext, ClusterLevel})`, `Glyph{ID, Cluster, XAdvance, YAdvance, XOffset, YOffset}`, `ScriptOf`, `ScriptDirection`, `ParseFeature` |
| `unicode/bidi` | `Resolve(text, Direction)`, `Result.VisualRuns`, `Result.LineLevels`, `Result.Paragraphs` |
| `unicode/linebreak` | `NewBreaker(text).Next() (pos, mandatory)`, `Class(r)` for tailoring |
| `unicode/segment` | `Graphemes`, `FirstGrapheme` (fallback, carets, overflow-wrap), `Words` and `IsWordLike` (WordAt) |
| `unicode/width` | `EmojiPresentation`, `EmojiVariation` (emoji fallback) |
| `text/hyphen` | `Dict.Hyphenate(word) []Break`, `Break.Standard`, `Dict.Min`; `hyphen/patterns.Open` by the embedder |

Other sketches (names agreed or assumed):

| Sketch | Names layout relies on |
|---|---|
| web/dom | `NodeID` (process-wide, never reused; layout requires < 2^48 for HitTag), `Node.RenderData`/`SetRenderData` (the layout slot), `Dirty` with `DirtyContent`/`DirtyChildContent` and `Node.ClearDirty`, `UpdateStyleOptions.Changed(e, old)`, `Element.Style()`, `CharacterData.Data()` as WTF-8 with UTF-16 offsets, `Limits.MaxDepth` 512, `FormControl.Value()` for text fields |
| displaylist | `Recorder` (`FillRect`, `FillRRect`, `DrawBorder`, `DrawBoxShadow`, `DrawGlyphs`, `DrawImage`, `ClipRect`, `ClipRRect`, `PushLayer`, `HitRegion`, `BeginChunk`), `RRect`, `Paint`, `ImagePaint`, `Border`, `BoxShadow`, `GlyphRun`, `GlyphFlags`, `HitTag` (node id in the low 48 bits), `ChunkKey`, `Layer`/`Scroll`/`Property`, `Store.AddFont(data, index)`, `Store.AddImage`, `Replay`, `Compare`, `Tolerance` |
| web/fetch | `DestImage` and `DestFont`, `NewPotentialCORSRequest(url, client, dest, CORSSetting)`, `Response.Internal.Body` for decoders. Layout never imports fetch: the image loader implements `Replaced`, the font loader `fonts.Config.Load` |

## 20. Add-only proposals for existing packages

None of these is needed to start; each removes a workaround. All add
fields, functions or options; nothing changes behaviour for existing
callers.

**font/sysfont** (what is missing for CSS font matching and fallback):

1. `func Generic(name, lang string) []string`: installed-family preferences
   for every CSS generic (`serif`, `sans-serif`, `monospace`, `cursive`,
   `fantasy`, `system-ui`, `ui-serif`, `ui-sans-serif`, `ui-monospace`,
   `ui-rounded`, `emoji`, `math`, `fangsong`) per platform and language;
   `SansSerif` and `Monospace` stay. Today only sans and monospace exist.
2. `func Fallback(script, lang string) []string`: fallback families per
   script and language (Noto CJK JP/SC/TC/KR by `lang` for Han, Arabic,
   Hebrew, Devanagari, Thai, symbols, emoji), moving radui `text`'s hard-coded
   list (`text/system.go`) into the library where both can use it.
3. `type Index` with `func NewIndex(fonts []Font, read func(string) ([]byte, error)) *Index`
   and `func (*Index) Covering(r rune) []Font`: which installed faces map a
   code point, built lazily from cmaps and cached in memory (a disk cache
   later). Needed for fallback beyond the fixed lists ("no coverage query",
   PLAN fonts row).
4. `func Aliases() map[string][]string` (Linux): fontconfig `<alias>`
   prefer/accept lists read from `/etc/fonts`, so `Generic` follows the
   distribution's choices. Optional, later.

**font/sfnt** (feeding sysfont and fonts):

5. `Style.Width int` (OS/2 usWidthClass as a percentage, 50 to 200) and
   `Style.Oblique bool` (fsSelection bit 9, now merged into `Italic`), for
   `font-stretch` and italic-versus-oblique matching. `sysfont.Font` gets
   them through the embedded `sfnt.Info`.
6. `func (*Font) Coverage(yield func(lo, hi rune) bool)`: the cmap's mapped
   ranges (formats 4, 12, 13), for `sysfont.Index` and `unicode-range`
   intersection without probing every code point.
7. `Metrics.UnderlinePos, UnderlineThickness, StrikeoutPos,
   StrikeoutSize, SubscriptYOffset, SuperscriptYOffset int` from post and
   OS/2, for `text-decoration` and `vertical-align: sub/super`.

**font/shape**:

8. `Glyph.Flags` with `UnsafeToBreak` and `UnsafeToConcat` (HarfBuzz's
   `HB_GLYPH_FLAG_UNSAFE_TO_BREAK` / `_CONCAT`), so line breaking reuses
   glyphs at safe breaks instead of re-shaping (section 8).

**unicode/linebreak**:

9. `type Options struct { Strictness Strictness; WordBreak WordBreak }` and
   `func NewBreakerOptions[T Text](s T, o Options) *Breaker[T]`: CSS
   `line-break` loose, normal, strict, anywhere and `word-break` break-all,
   keep-all as UAX #14 tailorings inside the pair rules, replacing layout's
   post-filtering with `Class`. The zero Options are today's behaviour.

No change is needed in `unicode/bidi`, `unicode/segment`, `text/hyphen` or
`web/css/cascade` for Stage 1.

## 21. Conformance and test plan

Light runs only on the shared machine; the full WPT run is CI's.

**Unit tests** (in package, small, fast):

- `Unit`: saturation, `MulDiv` rounding, `Px` edge cases (NaN, ±Inf).
- `Snapping`: the six rules at 1×, 1.25×, 1.5×, 2×, 3× with adjacent-box
  no-gap checks.
- `Computer`: table tests against the cascade's Chrome corpus
  (`web/css/cascade/testdata/cases.txt` values for lengths, font sizes,
  border widths), and `Length.Resolve`.
- Box tree: golden text dumps (kind, node, anonymous, display) for the CSS 2
  9.2 examples, `display: contents`, block-in-inline, markers, generated
  content.
- BFC: the margin-collapsing cases of CSS 2 8.3.1 as a table of strut
  inputs and expected offsets.
- IFC with a fixed-advance test font (every glyph 1 em, like Ahem): the CSS
  Text 3 white-space table, break opportunities per `word-break`,
  `overflow-wrap`, `line-break`, `hyphens`; bidi visual order checked
  against `BidiCharacterTest.txt` lines fed through one IFC.
- Fonts: CSS Fonts 4 matching examples, fallback per cluster (emoji ZWJ
  sequences, variation selectors, combining marks), unicode-range splits.
- Queries: round trips: for every grapheme boundary p of a test page,
  `PositionAt(center of CaretRect(p)) == p`; selection rects cover exactly
  the selected glyphs; `HitTest` agrees with `displaylist.Scene.HitTest`.
- Incremental: random mutation sequences, then compare the incremental
  fragment tree with a from-scratch layout of the same document (must be
  identical). This is the main guard on the cache.
- Determinism: the same dumps on linux/amd64 and darwin/arm64 (CI runs
  both); windows/amd64 builds.

**WPT reftests through the CPU oracle.** A harness (`internal/wpt`, run with
`WPT_DIR` pointing at a web-platform-tests checkout, skipped when unset,
like the other corpora in radlib) takes every test with `<link rel=match>`
or `rel=mismatch` in the chosen directories:

1. Parse test and reference with web/html (web/dom once merged); cascade
   with `UserAgentSheets` and `DocumentSheets` loading from the checkout;
   `Computer` with an 800×600 viewport and scale 1 (WPT's defaults).
2. Fonts: only the WPT `/fonts` directory (Ahem and the few others there),
   no system fonts, so results do not depend on the machine.
3. Lay out, paint with `web/layout/paint`, `displaylist.Replay` onto a
   `gfx.Surface`, and compare test and reference with `displaylist.Compare`,
   tolerance from the test's `<meta name=fuzzy>` (else exact).

**How references are produced without a browser.** WPT references are
themselves HTML pages that draw the expected result with simpler CSS
(absolutely sized blocks, borders, Ahem squares) or PNG images. Both sides
are rendered by our engine and the CPU oracle; a PNG reference is decoded
and compared directly. No browser runs at test time. Because a shared bug
can make test and reference agree wrongly, two checks back the suite:

- a **geometry oracle**: `testdata/chrome.sh` (the same approach as
  `web/css/cascade/testdata/chrome.sh`) records, once and offline, every
  element's `getBoundingClientRect()` for a few hundred tests and the
  reference pages in headless Chrome, with Ahem only; the dumps are checked
  in, and tests compare our `ClientRects` with them to 1/64 px (Chrome's
  LayoutUnit is also 1/64 px);
- reference pages are also run as their own tests against the geometry
  oracle, so a wrong reference rendering shows up.

Tests needing script (`class=reftest-wait`, testharness.js) are skipped and
counted; those using WPT's `check-layout-th.js` `data-expected-*`
attributes are evaluated by a small Go reader of the attributes, without JS.
An expectations file (`testdata/wpt-expectations.txt`, PASS, FAIL with
reason, SKIP with reason) is checked in; CI fails when a PASS regresses, and
the pass counts per directory go in the README Testing row.

Directories, in milestone order: `css/CSS2/normal-flow`, `box-display`,
`margin-padding-clear`, `linebox`, `visudet`, `text`, `bidi-text`,
`visuren`, `visufx`, `generated-content`, `lists`; `css/css-display`
(contents), `css/css-text` (`white-space`, `line-breaking`, `word-break`,
`overflow-wrap`, `hyphens`, `text-align`), `css/css-fonts/matching`,
`css/css-overflow`; then for 1b `css/CSS2/floats`, `floats-clear`,
`positioning`, `abspos`, `zindex`, `css/css-position`.

**Fuzzing.** `FuzzLayout(html, css)` with small limits: no panics, steps
within `MaxSteps`, fragments within saturation bounds, identical output on
two runs; `FuzzIFC` (random text, bidi controls and styles in one IFC);
`FuzzFontFace` (random `@font-face` rules and font bytes, through
`ParseFontFace`, `woff.Decode` and `sfnt.Parse`).

**Benchmarks.** First layout and one-character relayout on three corpus
pages (an article, the HTML spec's single-page subset, a long table-free
list), tracked against the targets in section 1.

## 22. Milestones

| # | Work | Size |
|---|---|---|
| L1 | Units, `ComputedStyle`, `Computer`, `HTMLDocument` adapter, box tree | M |
| L2 | BFC without floats: margins, heights, replaced elements, intrinsic sizes | M |
| L3 | `fonts`: matching, fallback, web font loading, metrics | M |
| L4 | IFC: text content, bidi, itemization, shaping, breaking, white-space, hyphens, line boxes, vertical-align, text-align | L |
| L5 | Paint walker, `web/layout/paint` emitter (after displaylist D1/D2), WPT harness, geometry oracle | M |
| L6 | Overflow, scroll metadata, hit testing, caret, selection, IME | M |
| L7 | Incremental relayout, caches, `DirtySource`, limits, fuzzing | M |
| L8 (1b) | Floats and clear | L |
| L9 (1b) | Relative, absolute, fixed, sticky positioning, stacking contexts | M |
| L10 (1c) | Lists polish, `::first-line`, `::first-letter`, `text-overflow`, quirks | S-M |

Together L (5-20k lines), matching the PLAN estimates for block and inline
plus floats and positioning.

## 23. Risks

- **Re-shaping cost** without unsafe-to-break flags (proposal 8). Mitigation:
  re-shape only words at the break; measure on CJK and Arabic pages.
- **Variable fonts** are unsupported in font/sfnt: many web fonts are
  variable and will render at the default instance. Visible on real sites.
- **Thai, Lao, Khmer, Myanmar** break only at spaces (no dictionary
  breaker): long unbroken lines overflow.
- **Margin collapsing with floats** is the hardest part of CSS 2 (LayoutNG
  needed years). Mitigation: 1a without floats, the strut and BFC-offset
  model from the start, WPT plus the incremental-versus-scratch check.
- **Reference self-consistency.** Self-rendered references can share a bug
  with the test; the Chrome geometry oracle covers only geometry, not paint.
  Some CSS 2 references use tables, which Stage 1 lays out as blocks; those
  tests are expected failures until Stage 2.
- **Restyle dominates relayout.** The cascade takes about 125 µs per element
  on a large sheet (PLAN), and Stage 1 restyles whole subtrees; a fast
  layout cache does not help if every keystroke restyles a large subtree.
- **Stage 2 fallbacks** make flex- and grid-based sites look broken, which
  will read as layout bugs. Diagnostics name them.
- **Budget aborts** can leave a heavy page blank (section 18, Open
  question 4).
- **Memory.** Persistent fragments and per-IFC shaped runs on a 2-million-
  node page: to be measured; `MaxBoxes` is the backstop.

## 24. Open questions

1. **Units.** Fixed point 1/64 px (`Unit`) as argued in section 16, against
   float32. *Recommendation:* fixed point. For displaylist's open question 2
   (glyph positions float32 or 26.6): float32 in Pictures is fine; layout
   converts with `Unit.Float()` at emit time.
2. **Input type.** `layout.Node` interface against concrete `*dom.Node`.
   *Recommendation:* keep the interface (tests on web/html now; radui's
   document view can feed non-DOM trees), with a small adapter for web/dom
   (`web/layout/domnode`, after both merge) that implements `Node` and
   `DirtySource`. Interface calls cost a little; measure.
3. **Where CSS font matching lives.** `web/layout/fonts` or a new
   `font/match`. *Recommendation:* start under layout; promote when a second
   user appears (SVG text, radui).
4. **Budget exhaustion.** Abort and keep the previous tree (this sketch), or
   render partially. *Recommendation:* abort; niton retries once with 4× the
   budget, then shows a "page too complex" notice. Set defaults from corpus
   measurements before merging.
5. **Scrollbar width in tests.** *Recommendation:* 0 (overlay) in the
   product and in WPT runs; mark the few tests that assume classic
   scrollbars.
6. **Atomic inline breaking.** CSS Text 3 5.1 (always an opportunity before
   and after) against UAX #14's CB rule. *Recommendation:* follow CSS Text
   3, as WPT `css-text/line-breaking` expects.
7. **Stage 2 fallback.** Lay out flex, grid and tables as flow-root.
   *Recommendation:* yes, with diagnostics; `display: none` would hide
   content.
8. **Lang and `dir=auto`.** web/dom has no `Lang()` and directionality is
   the HTML layer's. *Assumption:* the adapter walks ancestors for `lang`
   and the HTML layer maps `dir=auto` to a presentational hint.
   *Recommendation:* ask web/dom for `Element.Lang()` (cached, invalidated
   on lang attribute changes).
9. **Pseudo-element styles.** web/dom says layout computes them with
   `c.Style`. *Assumption:* `Node.PseudoStyle` (adapter) does that and the
   Tree caches per element, dropped on `ChangeStyle`. Agree with the DOM
   sketch.
10. **Viewport-unit restyle.** Stage 1 restyles everything on resize.
    *Recommendation:* accept for Stage 1; if profiling shows it, propose an
    add-only cascade flag recording which styles used viewport units.
11. **Display-list keys.** *Assumption:* `HitTag = NodeID | part<<48` (part
    0 box, 1 text, 2 scrollbar) and `ChunkKey = NodeID<<4 | PaintPhase`;
    both need NodeID < 2^48 from web/dom. *Recommendation:* displaylist and
    web/dom document these.
12. **Selection colours.** *Recommendation:* system Highlight and
    HighlightText in Stage 1; `::selection` and the Highlight API later.
13. **`::first-line` and `::first-letter`.** *Recommendation:* 1c, after
    floats, since first-letter is usually floated.
14. **Paint emitter location.** *Recommendation:* `web/layout/paint` in
    radlib, landing with displaylist D1, so the WPT harness stays in
    radlib and needs no radui.
15. **Hyphenation data.** *Recommendation:* niton passes
    `hyphen/patterns.Open` behind a cache (macOS ships no dictionaries;
    1.3 MB binary cost), layout imports only `text/hyphen`.
16. **Image and font loading.** *Assumption:* the image loader builds
    requests with `NewPotentialCORSRequest(..., DestImage, setting from the
    crossorigin attribute)`, fonts with destination font in cors mode; both
    live outside layout. Confirm with the fetch sketch that a font request
    in cors mode with same-origin credentials is expressible.
