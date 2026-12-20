# font/fontset and font/fontconfig: API sketch

## Pick-up notes (paused 2026-12-09, Josh paused large feature work)

**Done.** Full API skeleton for font/fontset (Library, Set, List, Runs,
Description, FontFace, ParseFontFace, MatchStyle, Coverage, Sanitize,
ResolveFeatures, Fetcher hook, font-display timeline types) and
font/fontconfig (Load, Parse, Substitute, Dirs, Rejected). Package docs and
godoc written for the documentation gate; compile-only Examples; skipped
WPT-derived MatchStyle table test. Builds and vets on linux/amd64,
darwin/arm64, windows/amd64. This DESIGN.md is complete for review.

**Next.** (1) Independent review of this sketch. (2) Get web/layout's
answer on the names (open question 12) and displaylist's on the oblique
angle (question 13). (3) Land sfnt proposals P1-P4. (4) Implement
MatchStyle and Coverage first (pure, testable), then fontconfig, Library,
Set loading. Add Output lines to the Examples as they start working.

**Open questions.** Section 14 (15 items, each with a recommendation);
the blocking ones are 1 (placement), 2 (sfnt proposals), 4 (sharing key)
and 12 (layout names).

Status: sketch for review, 2026-12-09 (US Central). Library Manager brief
"API sketch brief (radlib-go / radui-go)", Stage 1 text for niton. Every
function body panics with "unimplemented" unless trivial. The planned
package docs are `doc.go` in both packages (documentation gate, PLAN.md
top); runnable Examples are in `example_test.go` (they compile now and get
`// Output:` lines with the implementation).

Branch `sketch/font-match`. Consumer: the web/layout sketch
(`sketch/web-layout`), which has a placeholder `web/layout/fonts` that this
package is meant to replace (section 11).

## 1. Goals and non-goals

Goals (Stage 1, "start simpler"):

- CSS Fonts 4 font matching over installed fonts and `@font-face`: family
  list, font-width, font-style with oblique angles, font-weight, composite
  faces split by `unicode-range`, cluster matching, first available font.
- Generic families mapped to installed fonts: fontconfig on Linux (parsed
  in pure Go), built-in tables on macOS, a table on Windows (second class).
- Installed font fallback by script and language, with a coverage query
  fast enough to run per grapheme cluster in line layout. Coverage cached
  in memory, optionally on disk.
- `@font-face` loading: descriptor parsing from web/css rules, `src` with
  `local()`, `url()`, `format()`, `tech()`; a fetch hook; WOFF/WOFF2 via
  font/woff; a sanitizer gate for untrusted fonts; lazy loading driven by
  `unicode-range`; the font-display timeline; change notification.
- Feature plumbing: `font-feature-settings`, `font-variant-*`,
  `font-kerning`, letter-spacing, `font-language-override` into
  `shape.Feature` and `shape.Options.Language`.
- A process-wide cache shared by all documents, with explicit locking.

Non-goals for Stage 1 (hooks left where cheap):

- Rendering variable fonts (font/sfnt has no `fvar`/`gvar`/`HVAR`/`avar`;
  section 9). Matching and the variation values are computed anyway.
- `@font-feature-values` and the functional `font-variant-alternates`
  values; `@font-palette-values` / `font-palette` (font/color has CPAL
  palettes, so this is small later).
- `font-size-adjust` (needs only `FirstAvailable` metrics; Stage 2).
- Synthetic small caps and sub/superscripts.
- The script-visible `FontFace`, `FontFaceSet` objects and `document.fonts`
  (JS is later; `Set.Load`, `Set.Status`, `Set.Ready`, `Set.FaceState` are
  what they will sit on).
- Line breaking, shaping, painting: layout, font/shape, font/color.

## 2. Spec sections implemented

CSS Fonts Module Level 4, editor's draft (source read from
w3c/csswg-drafts `css-fonts-4/Overview.bs`):

| Section | What | Where |
|---|---|---|
| [2.1 font-family](https://drafts.csswg.org/css-fonts-4/#font-family-prop), [2.1.3 generic families](https://drafts.csswg.org/css-fonts-4/#generic-font-families) | `ParseFamilyList`, `Generic`, `Library.GenericFamilies` | style.go, library.go |
| [2.2 font-weight](https://drafts.csswg.org/css-fonts-4/#font-weight-prop) (bolder/lighter table) | `RelativeWeight` | style.go |
| [2.3 font-width](https://drafts.csswg.org/css-fonts-4/#font-width-prop), [2.4 font-style](https://drafts.csswg.org/css-fonts-4/#font-style-prop) | `Description.Width`, `Slant` | style.go |
| [2.7 font-synthesis](https://drafts.csswg.org/css-fonts-4/#font-synthesis-intro) | `Synthesis`, `Match.SynthBold/SynthSlant` | style.go, face.go |
| [3.1 font-display timeline](https://drafts.csswg.org/css-fonts-4/#font-display-timeline), [4.9 font-display](https://drafts.csswg.org/css-fonts-4/#font-display-desc) | `FontDisplay`, `Timeline`, `Period` | face.go, set.go |
| [4 @font-face](https://drafts.csswg.org/css-fonts-4/#font-face-rule): family, [src](https://drafts.csswg.org/css-fonts-4/#src-desc), [style descriptors](https://drafts.csswg.org/css-fonts-4/#font-prop-desc), [unicode-range](https://drafts.csswg.org/css-fonts-4/#unicode-range-desc), [feature/variation descriptors](https://drafts.csswg.org/css-fonts-4/#font-rend-desc), [metric overrides](https://drafts.csswg.org/css-fonts-4/#font-metrics-override-desc), [font-language-override](https://drafts.csswg.org/css-fonts-4/#font-language-override-desc) | `ParseFontFace`, `FontFace`, `Source`, `Override` | face.go |
| [5.1 localized name matching](https://drafts.csswg.org/css-fonts-4/#localized-name-matching) | `EqualFamily` (full case folding, no normalization) | style.go |
| [5.2 matching font styles](https://drafts.csswg.org/css-fonts-4/#font-style-matching) steps 1-8, first available font | `MatchStyle`, `Set.Match`, `List.Runs`, `List.FirstAvailable`, `Library.Fallback` | face.go, set.go, library.go |
| [5.3 cluster matching](https://drafts.csswg.org/css-fonts-4/#cluster-matching) | `List.Runs`, `Coverage.HasAll` | set.go, coverage.go |
| [6.x font-variant-*](https://drafts.csswg.org/css-fonts-4/#font-variant-prop), [6.12 font-feature-settings](https://drafts.csswg.org/css-fonts-4/#font-feature-settings-prop), [7.1 default features](https://drafts.csswg.org/css-fonts-4/#default-features), [7.2 precedence](https://drafts.csswg.org/css-fonts-4/#feature-variation-precedence) | `Variants`, `ResolveFeatures` | features.go |
| [8.2 font-variation-settings](https://drafts.csswg.org/css-fonts-4/#font-variation-settings-def), [8.1 font-optical-sizing](https://drafts.csswg.org/css-fonts-4/#font-optical-sizing-def) | carried as `UsedFont.Variations` (hook) | font.go |
| [9.x font-variant-emoji](https://drafts.csswg.org/css-fonts-4/#font-variant-emoji-prop) | `EmojiVariant`, emoji preference in `Runs` | features.go, set.go |
| [11 font tech and formats](https://drafts.csswg.org/css-fonts-4/#font-technologies-formats) | `Format`, `Tech`, `SupportedTech` | face.go |
| [Privacy](https://drafts.csswg.org/css-fonts-4/#privacy) (installed fonts as fingerprint) | `Exposure` | library.go |

Other: [WOFF 2.0](https://www.w3.org/TR/WOFF2/) and WOFF 1.0 via
font/woff; [UAX #29](https://www.unicode.org/reports/tr29/) graphemes via
unicode/segment; [UTS #51](https://www.unicode.org/reports/tr51/) emoji
presentation via unicode/width; fontconfig's
[fonts-conf(5)](https://www.freedesktop.org/software/fontconfig/fontconfig-user.html)
for font/fontconfig.

Note: CSS Fonts 4 dropped the `emoji` generic ("Dropped the emoji generic
font-family, because the font-variant-emoji property covers the desired
functionality better", changes section); `<generic-font-complete>` in
webref and web/css/property matches. Open question 6.

## 3. Data model

```
Library (process)                       Set (document)
  installed index (atomic snapshot)       []*FontFace (@font-face, cascade order)
    []*FontFace with *InstalledFile       per web face: LoadState, Period, timer, *Font
    family -> faces (all localized names) Match cache: Description key -> *List
    page index for fallback               pending Changes, Ready channel
  generic map (fontconfig / table)        bytes accounted (MaxDocumentFontBytes)
  Font cache: file#index or
    (partition, sha256) -> *Font        List (one per Description)
  Fallback memo                           per family: Match (faces, matched values)
                                          cluster memo -> *UsedFont
Font (shared, immutable)
  SFNT, Shape, Color, Coverage, Data    UsedFont (immutable, pointer-compared)
                                          Font, Face, Size, Scale, Metrics,
                                          Variations, SynthBold, SynthSlant,
                                          Invisible, Features, Language
```

- **Description** is the request (computed font properties). Zero fields
  are initial values. `Set.Match` copies it as the cache key.
- **FontFace** is a candidate face, installed or `@font-face`. Descriptor
  ranges: `Range{}` and `SlantRange{Set:false}` mean `auto` (match as
  normal, do not clamp variations), per section 4.3 of the spec. An
  empty `UnicodeRange` means all of Unicode; `NoRange` marks a range that
  matched nothing, so the zero value never hides a face.
- **Font** is a loaded file face: `sfnt.Font`, `shape.Font` (caches plans),
  `color.Font` (nil without colour tables), `Coverage`, and the sfnt bytes.
- **UsedFont** is a Font at a size with what applies to it. `List` returns
  the same pointer for the same (face, Description), so layout and the
  display list compare by pointer.
- **Coverage**: 4352 page pointers, each to a 32-byte bitmap or one of two
  shared "full"/"empty" pages. `Has` is two loads and a bit test.
- **Run** is `{Start, End, Font *UsedFont, Missing, Pending}`, byte offsets
  on grapheme boundaries.

Matching values and units: weights are CSS numbers 1-1000; widths
percent; oblique angles degrees, positive forward. OpenType `slnt` has the
opposite sign (positive leans backward), so a matched `oblique 45deg`
becomes `slnt = -45` in `UsedFont.Variations`. Sizes and metrics are CSS
px (float32 for sizes, matching layout's Description; float64 for
metrics). Glyph data stays in font units; `UsedFont.Scale` converts.

### Matching (MatchStyle)

Implements step 4 exactly as the spec text reads (quoted rules, not a
distance heuristic), as a search over each face's range:

1. width: if a face's range contains the request, keep those; else for
   <= 100% look below descending then above ascending, for > 100% the
   reverse; keep faces containing the found value.
2. style: the italic, oblique >= 11deg, 0 < oblique < 11deg, the negative
   mirrors, and normal orders of section 5.2 step 4.2, with italic faces as
   `ital` 1 and normal faces as oblique 0deg. Matching italic and oblique
   are distinguished for `@font-face`; installed faces are italic when
   fsSelection ITALIC is set, oblique (angle from `post.italicAngle`,
   negated) when OBLIQUE is set (sfnt proposal P3).
3. weight: the 400-500, < 400 and > 500 search orders.

Synthesis: `SynthBold` when the request is >= 600 and the match < 600;
`SynthSlant` = requested angle (14 for italic) when the request is not
normal and the match is normal, subject to `font-synthesis`. Composite
faces (same descriptors, different `unicode-range`) survive together and
are tried in reverse rule order (step 5).

### Per-cluster choice (List.Runs)

For each grapheme cluster: for each family, the matched face set; for a
composite, members in reverse order; a member whose `unicode-range`
excludes the base character is skipped without loading (this is the lazy
load: `font-face-unicode-range-no-match-no-download`); an unloaded member
that includes it starts loading; a loaded member is used if its Coverage
has the whole cluster (or the NFC composition of it, step 5.3.1.2, via
unicode/norm). Then installed fallback (`Library.Fallback`). Variation
selector sequences go to installed fallback before dropping the selector.
Then the longest supported prefix, the rest matched per character. No font
at all: `Missing` with the first available font (draw `.notdef` or a hex
box; on macOS `LastResort.otf` is used when present).

Memo: each List keeps a small map from (first code point, cluster length
class) to its decision while no face of the list changes state; Latin text
costs one memo hit plus one `Coverage.Has` per cluster.

### Installed font fallback (Library.Fallback)

Order: (1) per-script and per-language family list: from fontconfig
`<match>` rules with `lang` tests on Linux (`Substitute` with the
cluster's language), else the built-in table (section 5); `lang` picks CJK
variants (ja, zh-Hans, zh-Hant, zh-HK, ko) using intl/locale `Maximize`
for script when the tag has none; (2) faces of the same generic class
(serif/sans/mono from fontconfig's aliases, else OS/2 sFamilyClass/PANOSE)
covering the cluster; (3) any face covering it, through a page index
(code point page -> faces with any coverage there). Ties: style distance
(MatchStyle over the candidate family), then exposed before unexposed,
then a stable order (path, index). Emoji requests try colour faces
(`InstalledFile.Color`) first; `EmojiText` tries non-colour faces first.

## 4. Generic families

| Generic | Linux (fontconfig; fallback table) | macOS (built-in) | Windows (later) |
|---|---|---|---|
| serif | `Substitute(serif)`; Noto Serif, DejaVu Serif, Liberation Serif | Times | Times New Roman |
| sans-serif | `Substitute(sans-serif)`; Noto Sans, DejaVu Sans, Liberation Sans | Helvetica | Arial |
| monospace | `Substitute(monospace)`; DejaVu Sans Mono, Noto Sans Mono | Menlo (sysfont.Monospace) | Consolas |
| cursive | `Substitute(cursive)`; nothing installed is common, then skipped | Apple Chancery | Comic Sans MS |
| fantasy | `Substitute(fantasy)`; skipped if none | Papyrus | Impact |
| system-ui | `Substitute(system-ui)`; then sysfont.SansSerif | SF Pro (`SFNS.ttf`, variable: default instance) | Segoe UI |
| math | `Substitute(math)` (45-generic.conf lists XITS, STIX Two, Latin Modern Math) | STIX Two Math | Cambria Math |
| emoji | `Substitute(emoji)` (Noto Color Emoji ...) | Apple Color Emoji (sbix) | Segoe UI Emoji |
| ui-serif / ui-sans-serif / ui-monospace / ui-rounded | none: skipped | New York / SF Pro / SF Mono / SF Pro Rounded | Segoe UI for ui-sans-serif, else skipped |
| generic(fangsong, kai, ...) | `Substitute` of fontconfig names where configured, else skipped | STFangsong, Kaiti SC where installed | FangSong, KaiTi |

`Options.Generics` (browser settings) overrides any row. Per-language
rows (macOS and the Linux fallback table): ja Hiragino Sans / Noto Sans
CJK JP; zh-Hans PingFang SC / Noto Sans CJK SC; zh-Hant PingFang TC / Noto
Sans CJK TC; zh-HK PingFang HK / Noto Sans CJK HK; ko Apple SD Gothic Neo
/ Noto Sans CJK KR; Arab Geeza Pro / Noto Sans Arabic; Hebr Arial Hebrew /
Noto Sans Hebrew; Deva Kohinoor Devanagari / Noto Sans Devanagari; Thai
Thonburi / Noto Sans Thai; other scripts "Noto Sans <Script name>".

## 5. System fonts and fontconfig

**Scanning.** `font/sysfont.Scan(dirs...)` (reads `sfnt.ReadInfo` per
face, bounded walk since v0.4.0) gives the faces. Dirs: `sysfont.Dirs()`
plus fontconfig `<dir>` entries; on macOS also
`/System/Library/AssetsV2/com_apple_MobileAsset_Font*/` (fonts macOS
downloads on demand, such as many CJK families, live there, and CoreText
would find them; open question 3). Files rejected by `<selectfont>` are
dropped. Coverage needs the cmap, which `ReadInfo` does not load: the
first scan parses each face's cmap (sfnt proposal P1) and, with
`Options.CacheDir`, writes the persistent cache. `Library.Scan` is
re-run when sys/fswatch reports a change in a font directory (the
embedder wires this; Library starts no watchers).

**Persistent cache.** One file, `fontset-v1.cache`, written to a temp file
and renamed. Header with format version and a SHA-256 of the body; per face: path, size, mtime, index, names, style, flags, coverage
ranges. The file is user-writable, so it is parsed as untrusted (bounds,
counts capped by `MaxCmapGroups`), and any mismatch discards it whole. We
do not read fontconfig's own `*.cache-9` files: they are an mmap layout
with pointers-as-offsets that changes with fontconfig versions.

**fontconfig without cgo: yes.** fonts.conf is XML; `encoding/xml` reads
it (it does not expand external entities). font/fontconfig implements only
what family substitution needs (package doc). On this machine
(fontconfig 2.15) the elements that matter are `<alias>` (357), `<match>`
(54, mostly `lang`/`family` tests, plus `target="font"` hinting rules we
skip), `<include>`, `<dir>`, `<selectfont>`. Rules testing other
properties are skipped, not guessed. We do not reimplement fontconfig's
scoring: CSS matching picks the face within a family, which is what CSS
requires anyway.

Example the oracle checks: `fc-match -s 'sans-serif:lang=ja'` here gives
IPAPGothic first (from `65-fonts-ipafont-gothic.conf`, whose family name
is localized as "IPA Pゴシック", which is why localized names, proposal
P2, matter).

## 6. @font-face loading

**Parsing.** `cascade.Cascade.AtRules("font-face")` returns
`*cascade.AtRule{Rule *css.Rule, Sheet, Origin, Layer}` in cascade order,
already filtered by `@media`/`@supports`; `Rule.Decls` are
`css.Declaration{Name, Value []css.Value}`. web/css re-tokenizes
`unicode-range` values with `Tokenizer.UnicodeRanges`, giving
`UnicodeRange` tokens with `Start`/`End`, so `ParseUnicodeRange` needs no
tokenizer of its own. web/css/property has no `@font-face` descriptor
grammars (only property grammars from webref), so `ParseFontFace` checks
descriptor grammar itself, reusing `property.ParseSyntax` and
`Registry.Match` with the descriptor definitions from the spec (for
example `auto | <font-weight-absolute>{1,2}`). `Set.Update` uses
`Sheet.URL` as the base URL and the referrer.

**State machine** per web face, in the Set:

```
Unloaded --(first needed by Runs/FirstAvailable, or Set.Load)--> Loading
  timer starts at that moment
Loading --(a source decodes and sanitizes)--> Loaded
Loading --(every source fails)--> Failed
Loading --(failure period begins)--> Failed (load may finish; result unused for this document)
```

Sources are tried in order: unusable ones (`Source.Usable` false) without
any request; `local(name)` through `Library.LocalFace` (full name or
PostScript name, subject to `Exposure`); `url()` through the Fetcher, then
`Sanitize`, then the Library's web font cache. A failure moves to the next
source.

**font-display** periods (Short = 100 ms, Long = 3 s by default):

| Value | Block | Swap |
|---|---|---|
| auto, block | Long | infinite |
| swap | Short | infinite |
| fallback | Short | Long |
| optional | Short | none |

During the block period `Runs` returns the fallback (the first family
already loaded, never starting loads) with `UsedFont.Invisible` and
`Run.Pending`; during the swap period the fallback, visible, `Pending`.
Each period change and each load result adds the family to `Changes` and
calls `Notify` (no locks held). `Ready()` closes when no load is pending.

**Fetch hook.** `Fetcher.FetchFont(ctx, FetchRequest{URL, Referrer,
MaxBytes})`. fontset does not import web/fetch (which is on main; fontset
stays independent of it). niton's adapter builds a
`fetch.Request` with `Destination = DestFont`, `Mode = cors`,
`Credentials = same-origin`, `Referrer = FetchRequest.Referrer`, the
document's `Client`, and returns the decoded body capped at `MaxBytes`.
CORS, CSP `font-src`, mixed content and the partitioned HTTP cache are
fetch's. `data:` URLs go through the same hook (web/fetch handles them
with net/dataurl).

**Lazy loading by unicode-range.** A face loads only when a cluster whose
base character is in its range needs it (spec step 5.1). Faces whose range
is outside the text are never fetched; the test with a counting fake
Fetcher checks this.

## 7. Limits for untrusted input

Web fonts and style sheets are untrusted; installed fonts and fonts.conf
are semi-trusted (still bounded).

| Limit | Default | Where |
|---|---|---|
| Fetched font size; decoded sfnt size (woff.Decode maxSize) | 30 MiB each (Chromium OTS) | `Limits.MaxFontBytes` |
| Decoded web fonts held per document | 256 MiB | `Limits.MaxDocumentFontBytes` |
| @font-face rules per document | 4096 | `Limits.MaxFaces` |
| src entries per rule; unicode-range entries per rule | 32; 4096 | `Limits.MaxSourcesPerFace`, `MaxRangesPerFace` |
| Table directory entries | 256 | `Limits.MaxTables` |
| cmap groups read for coverage | 65,536 | `Limits.MaxCmapGroups` |
| Concurrent loads per document | 6 | `Limits.MaxConcurrentLoads` |
| fonts.conf files, bytes, include depth | 1024, 8 MiB, 16 | `fontconfig.Options` |

What `Sanitize` checks (fail closed, `ErrRejected`): unique tags, tables
inside the file, no overlapping tables, head/maxp/hhea/hmtx sanity,
`numGlyphs >= 1` (65,535 is the format's own cap), outlines or colour
bitmaps present, CFF2 rejected, a usable cmap within the group cap, and
that sfnt parses the result. What it does not do: rewrite or drop tables
(OTS does). That is acceptable because font/sfnt, font/shape and
font/color read lazily with bounds checks and their own documented limits
(README "Limits": 4096 composite components, 65,536 charstring operators,
HarfBuzz's shaping and COLR budgets), are fuzzed, and no TrueType hinting
bytecode is executed anywhere in radlib or radui (no interpreter exists;
`fpgm`/`prep` are only copied by subsetting and WOFF). Web font names
never enter the installed index and never match `local()`.

## 8. Feature plumbing

`ResolveFeatures(face, desc, vertical)` builds the list in the
precedence order of section 7.2: (1) shaper defaults are left to
font/shape (it already enables `rlig liga clig calt locl ccmp mark mkmk`
and script features); (7) the face's `font-feature-settings` descriptor;
(10) `font-variant-*` and `font-kerning`; (11) letter-spacing turns off
`liga clig dlig hlig calt`; (13) `font-feature-settings`. One entry per
tag, later wins; `normal` changes nothing. The value-to-tag table is in
the godoc of each constant (features.go), from the property definitions:
`small-caps` smcp, `all-small-caps` c2sc+smcp, `oldstyle-nums` onum,
`diagonal-fractions` frac, `jis04` jp04, `sub` subs, `historical-forms`
hist, and so on. `font-language-override` becomes
`shape.Options.Language = "x-hbot-<8 hex digits>"`, which font/shape
already parses (HarfBuzz's private-use tag, `tags.go privateUseTag`).
`UsedFont.ShapeOptions` fills `Features` and `Language`.

This replaces the web/layout sketch's `ComputedStyle.FontFeatures`: the
descriptor step depends on the matched face, so features cannot be
resolved per element.

## 9. Variable fonts (gap)

font/sfnt reads no `fvar`, `gvar`, `avar`, `HVAR`, `MVAR` and rejects
CFF2; font/shape and font/color draw the default instance (README "Known
gaps"). fontset therefore:

- matches on `@font-face` descriptor ranges (which is what the spec
  matches on) and on installed faces' OS/2 values;
- computes `UsedFont.Variations` (wght, wdth, slnt or ital, opsz from
  `font-optical-sizing`, the descriptor's and the property's
  `font-variation-settings`), clamped to the descriptor ranges unless
  `auto`, so tests can assert them now;
- marks files with `fvar` (`InstalledFile.Variable`, `Font.Variable`) and
  does not advertise `tech(variations)`, so `src` lists that offer a static
  alternative pick it.

When sfnt gains variations (L, separate work item), it needs: axis list
and named instances (to fill face ranges from `fvar` for `auto`
descriptors, and for `font-named-instance`), `Font.Instance(coords)` or
coordinates passed to `LoadGlyph`/`GlyphAdvance`, and the same in shape
(GSUB/GPOS FeatureVariations, GDEF var store) and color (variable COLR).
The second clamp of step 7.2.2 ("to the values supported by the font")
then uses the axis ranges. No fontset API changes.

## 10. Concurrency and ownership

- **Library**: one per process, shared by pointer. The installed index is
  an immutable snapshot behind `atomic.Pointer`; `Scan` builds a new one
  and swaps it, so readers never lock. The Font cache is a mutex-guarded
  map of entries, each with a `sync.Once` (single flight per file); the
  mutex is never held during file I/O or parsing. Resident fonts are kept
  in an LRU bounded by `MaxResidentBytes`, and the map holds
  `weak.Pointer[Font]` (Go 1.24 `weak`) so a Font in use by any document
  is found again rather than reloaded. The fallback memo is a sharded map
  of immutable values. Library never calls user code and starts no
  goroutines except inside a `Scan` call.
- **Set**: one mutex for face states, the Match cache and pending
  changes. Loads run in goroutines bounded by a semaphore of
  `MaxConcurrentLoads`; the Fetcher, `Sanitize` and Library calls happen
  without the Set lock; results are committed under it, then `Notify` is
  called after unlocking. Timers come from `Clock.AfterFunc`. `Close`
  cancels contexts and stops timers; no goroutine outlives a load
  in flight at Close by more than the Fetcher's ctx handling.
- **Lock order**: Set.mu, then Library locks, never the reverse (Library
  does not know Sets). No callback runs under a lock.
- **List**: the per-family matches are immutable; the cluster memo is
  copy-on-write (`atomic.Pointer` to a map), so concurrent `Runs` calls on
  one List do not block each other.
- **Ownership**: the Set owns its web faces and accounts their decoded
  bytes; Fonts are owned by whoever references them (GC), cached by the
  Library. Lists are valid until the next `SetFaces` (they still work
  after; they just stop seeing new faces). `UsedFont` and `Font` are
  immutable and outlive everything that produced them.
- **Sharing web fonts across documents**: by (partition, SHA-256 of
  decoded bytes), so two tabs of one site parse a font once, and one site
  cannot observe another's cache through parse timing (open question 4).

## 11. How it plugs into existing packages

Real exported APIs used (main at 35395dc, v0.4.0 plus):

- **font/sysfont**: `Scan(dirs ...string) []Font` (`Font{Path, Index,
  sfnt.Info}`), `Dirs()`, `SansSerif()`, `Monospace()`. `Match` is not
  used (it has no width or oblique angles); `Families` neither.
- **font/sfnt**: `ReadInfo(r, i) (Info, int, error)` (Family, Subfamily,
  FullName, PSName, Style{Weight, Italic, FixedPitch, ItalicAngle}, CFF),
  `Parse`, `ParseCollection` + `Collection.Font(i)`, `Font.GlyphIndex`,
  `HasTable`, `Table`, `NumGlyphs`, `UnitsPerEm`, `Metrics()`, `Name`,
  `Style()`, `GlyphAdvance`. Errors `ErrNotSfnt`, `ErrMalformed`,
  `ErrUnsupported` (CFF2, WOFF not decoded).
- **font/woff**: `Decode(b, maxSize)`, `IsWOFF`, `ErrFormat`,
  `ErrCorrupt`, `ErrTooBig`.
- **font/shape**: `NewFont(*sfnt.Font)`, `Feature{Tag, Value, Start,
  End}`, `Options{Script, Language, Features, ...}`, `ScriptOf(r)`,
  `Shape`/`ShapeString`.
- **font/color**: `New(*sfnt.Font)`, `HasCOLR()`, `HasBitmaps()`.
- **web/css**: `Rule`, `Declaration`, `Value`/`Token` (UnicodeRange
  tokens with Start/End). **web/css/cascade**: `Cascade.AtRules`,
  `AtRule`, `Sheet.URL`, `Style.Value` (satisfies `StyleSource`).
  **web/css/property**: `ParseSyntax`, `Registry.Match` for descriptor
  grammars.
- **unicode/segment** `Graphemes`; **unicode/width** `EmojiPresentation`;
  **unicode/norm** for the canonical-equivalence step;
  **intl/locale** `Parse`, `Tag.Maximize` for language to script;
  **sys/fswatch** (embedder side) for rescans.

**Add-only proposals** (no behaviour change for existing callers):

- **P1 sfnt** (landed for v1.2.0 by #126 as `sfnt.RangeSet`, `Font.Coverage`,
  `ReadCoverage(r, i, maxGroups)`; fontset reuses `sfnt.RuneRange`/`RangeSet`; DECISIONS.md
  2026-12-13): `func (f *Font) CharRanges(yield func(lo, hi rune, g0
  GlyphID) bool)` enumerating the chosen cmap subtable's groups (format
  4/12/13, bounded), so Coverage builds without probing 1.1M code points;
  and `func ReadCoverage(r io.ReaderAt, i int, maxGroups int)` that loads
  only the cmap, for scans.
- **P2 sfnt**: `func (f *Font) Names(id NameID) []string` with every
  Unicode name record (all languages), and `Info.Families`,
  `Info.FullNames` filled by `ReadInfo`, for localized name matching.
- **P3 sfnt**: `Style.Width int` (OS/2 usWidthClass, 1-9; 5 when absent)
  and `Style.Oblique bool` (fsSelection bit 9 separately from ITALIC);
  `Info` gets them through `Style`, so sysfont.Font does too.
- **P4 sfnt or shape**: `func (f *Font) VariationGlyph(r, vs rune)
  (GlyphID, bool)` exposing the cmap format 14 lookup shape already has
  internally (`variationGlyph`), for cluster matching of variation
  sequences.
- **P5 sfnt**: `HasTable("fvar")` already works; nothing needed until
  variations.

## 12. Conformance and test plan

**WPT** (css/css-fonts, sparse checkout read for this sketch). Matching
tests that need no script, as plain reftests through the WPT runner
(`be/sketch-wpt`) with the CPU oracle:

- `matching/font-weight-search-direction.html` (static Lato faces).
- `italic-oblique-fallback.html`, `font-face-unicode-range.html`,
  `font-face-unicode-range-2.html`, `font-face-unicode-range-nbsp.html`,
  `font-face-local-not-family.html`, `font-face-*-auto-static.html`
  (weight, style, stretch), `font-face-sign-function.html`,
  `size-adjust-unicode-range-system-fallback.html`,
  `matching/font-unicode-PUA-primary-font.html`,
  `matching/font-unicode-presented-as-emoji-outline.html`, and the crash
  tests `font-face-duplicate-rule-crash.html`,
  `font-face-local-css-wide-keyword-crash.html`,
  `font-size-adjust-generic-font-fallback-crash.html`.
- `reftest-wait` pages whose only script is `document.fonts.ready.then(()
  => remove reftest-wait)` (the four `matching/*` variable-axis tests,
  `font-face-unicode-range-stretch-isolation.html`,
  `remove-loaded-font-face-rule.html`): the runner recognizes that exact
  pattern and waits on `Set.Ready()` instead of running JS.

The four `matching/` tests that use `variabletest_matching.ttf`
(`fixed-stretch-style-over-weight`, `stretch-distance-over-weight-distance`,
`style-ranges-over-weight-direction`, `range-descriptor-reversed`) draw
bars scaled by the variation axes, so they cannot pass visually until
sfnt has variations. They are also turned into data tests now: their
`@font-face` descriptors and requests are transcribed, and the expected
face and matched values (decoded from the reference glyphs per the
directory README) are asserted on `MatchStyle` and `UsedFont.Variations`
(`match_test.go` has the first two, skipped until implemented). The
`*-variable.html` tests are expected failures until then. Tests needing
JS (`font-display/*`, `fallback-url-to-local`, `font-face-range-order`)
wait for the JS engine; their logic is covered by unit tests with a fake
Clock and Fetcher.

**Unit tests** with bundled fonts (font/sfnt/testdata: DejaVu subsets,
Cantarell and Inter subsets, `pair.ttc`, `composite.ttf`, `seac.otf`;
font/woff/testdata: `sub.ttf`, `sub.woff`, `sub.woff2`, `cff.woff2`;
font/shape/testdata `dejavu-shape.ttf`) loaded through
`Library.AddInstalled` with `Dirs: []string{}`:

- MatchStyle: every search order of section 5.2 step 4, table-driven
  from the spec's examples (fonts A-E of each figure) plus the WPT data.
- Coverage: built from cmap equals `GlyphIndex != 0` for every code point
  of each bundled font; `HasAll` with ZWJ/VS.
- Runs: mixed scripts, combining marks staying with their base, VS15/VS16,
  emoji presentation, composite faces in reverse order, lazy load (a
  counting Fetcher sees no request for out-of-range faces), Missing.
- Loading: fake Clock through each font-display row; Notify/TakeChanges;
  src fallback after a failing source; `Sanitize` rejections (overlapping
  tables, CFF2, oversize, WOFF bombs via font/woff).
- Features: every variant constant to its tags; precedence (descriptor vs
  variants vs settings vs letter-spacing).
- fontconfig: parse the system's `/etc/fonts` and compare
  `Substitute(generic, lang)`' first installed family with
  `fc-match --format '%{family[0]}' 'generic:lang=xx'` for serif,
  sans-serif, monospace, emoji, math over a language list (skipped when
  fc-match is absent); plus synthetic conf files for each edit mode.
- Fuzz: `FuzzSanitize`, `FuzzParseFontFace`, `FuzzParseUnicodeRange`,
  `FuzzFontconfig`, `FuzzPersistentCache`.
- Race: Runs from many goroutines on shared Lists while loads complete.
- Benchmark target: `List.Runs` on warm Latin text at most 50 ns per
  cluster on the reference machine; `Library.Fallback` memo hit below
  100 ns.

The load on the shared machine means the full WPT run happens on CI, not
here.

## 13. Risks

- **macOS coverage**: many CJK and Indic fonts are downloadable assets
  outside `sysfont.Dirs()`; without CoreText, fallback may miss fonts
  Safari finds. Scanning AssetsV2 covers downloaded ones only.
- **system-ui on macOS** is SF, a variable font: until variations, every
  weight is the default instance (synthetic bold covers 600+).
- **Synchronous installed font loads** in `Runs` read whole files (a CJK
  font is 15-25 MB) on the layout goroutine on first use. Mitigation:
  `Library` prewarm of the default and generic families at startup.
- **Memory**: no mmap (would need syscall.Mmap per platform; possible
  without cgo on Unix), so resident CJK fonts cost heap. LRU bounded.
- **Full case folding** for family names: Go has none built in;
  needs a CaseFolding.txt table (radlib's unicode packages are at Unicode
  18 and can generate it).
- **fontconfig rules** outside the modelled subset are skipped; a distro
  that relies on them (for example `<test name="prgname">`) gets a
  different order than fc-match. The fc-match oracle catches regressions
  on our CI images only.
- **Layout agreement**: names below are proposed, not yet agreed.

## 14. Open questions

1. **Package placement.** font/fontset (plus font/fontconfig) in place of
   the layout sketch's web/layout/fonts. Recommendation: font/fontset; it
   is useful outside the browser (radui's text and doc view), and layout
   imports it.
2. **sfnt proposals P1-P4.** Recommendation: accept; all are add-only and
   small (P1, P3 an hour each; P2 needs the name table walk; P4 exposes
   existing code).
3. **macOS CoreText fallback through sys/objc.** Recommendation: Stage 1
   uses file scanning (including AssetsV2) and the tables; add
   `CTFontCopyDefaultCascadeListForLanguages` behind the same `Fallback`
   API as Stage 1b if testing on a Mac shows gaps.
4. **Web font sharing key.** Recommendation: (partition, SHA-256), not
   SHA-256 alone; the saving across sites is small and the timing channel
   is real. `SetOptions.Partition` carries it.
5. **Persistent cache.** Recommendation: our own opt-in file in
   `Options.CacheDir` (niton sets `os.UserCacheDir()/niton`); do not read
   fontconfig's binary caches.
6. **`emoji` family keyword.** The spec dropped the generic. Recommendation:
   treat an unquoted `emoji` as the Emoji generic only when no `@font-face`
   or installed family is named "emoji"; revisit if WPT or interop says
   otherwise.
7. **Exposure default.** Recommendation: `ExposeBase` (zero value) for web
   content; radui apps that want every font set `ExposeAll`.
8. **`@font-feature-values` and functional alternates.** Recommendation:
   Stage 2, with `font-palette` and `@font-palette-values`.
9. **Sync vs async installed font loads.** Recommendation: sync (as
   browsers do), plus prewarm; revisit if profiling shows first-paint
   stalls.
10. **font-size-adjust.** Recommendation: Stage 2; it needs only
    `FirstAvailable().Font.Metrics.XHeight` and a size change in layout.
11. **Variable font support in sfnt.** Recommendation: a separate L work
    item after Stage 1 text works; fontset's hook (section 9) needs no API
    change.
12. **Names agreed with web/layout** (sent through the coordinator,
    answer pending): `Set`, `Set.Match`, `List`, `List.Runs`
    (`iter.Seq[Run]`), `Run`, `Description` (with `Width`, `Language`,
    `Size float32`), `FontFace`, `FontDisplay`, `GenericNone` adopted from
    layout; layout to take `Run.Font *UsedFont` in place of
    `Run.Face`+`Run.Synthesis` (and `TextRun.Face`), `FirstAvailable` for
    `Primary`, `RunOptions`, `SlantNormal/SlantItalic/SlantOblique`,
    forbid-bit `Synthesis`, no `ComputedStyle.FontFeatures`,
    `SetOptions{Library, Fetch, Notify}` + `TakeChanges` in place of
    `Config.Load/OnLoad`, and `SetFaces`/`Update` in place of
    `AddFace`/`RemoveFace`. Recommendation: as listed.
13. **Display list glyph flags.** displaylist (`sketch/displaylist`) has
    `GlyphFlags{SyntheticBold, SyntheticOblique}` without an angle and
    `Store.AddFont(data, index) FontID`. Recommendation: displaylist adds
    an oblique angle to `GlyphRun` (CSS asks for the requested angle, not
    a fixed 14deg), and paint keys `Store.AddFont(Font.Data, Font.Index)`
    on `fontset.FontID` so each Font is registered once.
14. **Windows.** Recommendation: the static table for Stage 1; later read
    `HKLM\...\FontLink\SystemLink` through sys/win32 for fallback chains
    rather than DirectWrite COM.
15. **Timeline values.** Recommendation: 100 ms and 3 s (Chrome, Firefox),
    overridable for tests and settings.

## 15. Dependencies on other sketches

- **web/fetch** (`sketch/fetch-origin`): a `Fetcher` adapter with
  destination font, mode cors, credentials same-origin; the partition key
  for `SetOptions.Partition`; CSP `font-src` in its hooks.
- **web/layout** (`sketch/web-layout`): consumer; names in question 12;
  computes `font-size` and passes px; itemizes bidi and script before
  `Runs`; relayouts on `TakeChanges`.
- **displaylist** (`sketch/displaylist`): question 13; carries
  `UsedFont.Invisible` (draw nothing) and, later, variation coordinates.
- **event loop** (`be/sketch-eventloop`): turns `Notify` into a rendering
  task.
- **WPT runner** (`be/sketch-wpt`): the `reftest-wait` +
  `document.fonts.ready` accommodation using `Set.Ready()`.
