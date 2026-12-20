# Bug hunt 4: web/, storage/, script/ (radlib-go main @ 99260141, worktree ~/work/wt-web)

Model: Opus 5.5. Repro tests: /mnt/project-files/reviews/bughunt4-radlib/repro-tests/{web/css,web/css/cascade,web/css/property,web/html}/zz_b4_web_test.go. All findings CONFIRMED by a failing test.

## WEB-1 (medium, bug): web/css/cascade: var() substitution memo keys on value addresses it does not keep alive, so a restyle can return another element's stale value

**What is wrong:** `Style.substituteWith` (web/css/cascade/custom.go:280-298) memoizes substitutions in the shared index under `substKey{&vs[0], len(vs), sig}`, where `sig` is built with `fmt.Appendf(sig, "%p/%d/%t;", p, len(val), found)` (custom.go:287): the *address* of each referenced custom property's value. The memo stores only that formatted string, not the slices, so once a Style (and its computed custom values) is garbage collected, a new custom value allocated at the same address with the same length matches the old key and the old substitution is returned.

**Trigger:** Compute a style, drop it, and compute it again with a different custom property value (an inline `style` change, a restyle after a DOM edit, any `Cascade.Style` call with new `Options.Inline`). `p{--y:var(--x); width:var(--y)}` with inline `--x:Npx`: restyle 5 returns `width: 4px`. Without forcing GC it still fails after ~500 restyles (iteration 544 in a loop of 200000).

**Impact:** Silently wrong computed values (any property using var()) in long-lived cascades that restyle elements; depends on allocator address reuse, so it is intermittent and hard to diagnose.

**Suggested fix:** Key the memo on something that cannot be reused while the entry exists: keep the referenced value slices in the memo entry and compare them (pointer and length) on hit, or key on a per-Style generation/ID instead of `%p`.

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
// The var() memo (substituteWith) keys on the address of each custom
// property value (fmt %p in substKey.sig) without keeping that value
// alive. Once a Style is collected, a new value can reuse the address
// and is handed the old substitution.
func TestB4SubstMemoStaleAddress(t *testing.T) {
	c := New(nil)
	c.Add(NewSheet("p{--y:var(--x); width:var(--y)}", Author))
	doc := html.ParseString("<p>x")
	el := selector.HTML(doc.Find(func(n *html.Node) bool { return n.IsHTML("p") }))
	for i := 1; i <= 2000; i++ {
		s := c.Style(el, Options{Inline: css.ParseDeclarations(fmt.Sprintf("--x:%dpx", i))})
		want := fmt.Sprintf("%dpx", i)
		if got := css.Serialize(s.Value("width")); got != want {
			t.Fatalf("restyle %d: width = %q, want %q", i, got, want)
		}
		runtime.GC()
	}
}
```
`go test -count=1 -run TestB4SubstMemoStaleAddress -v ./web/css/cascade` ->
```
zz_b4_web_test.go:42: restyle 5: width = "4px", want "5px"
--- FAIL: TestB4SubstMemoStaleAddress (0.13s)
```

## WEB-2 (low, bug): web/css/property: font shorthand drops its width keyword (font: condensed 12px serif resets font-width)

**What is wrong:** `expandFont` (web/css/property/expand.go:478-479) maps the `<font-width-css3>` part to `set("font-stretch", val)`, but the registry renames the legacy name font-stretch to font-width (registry.go:155 `legacyNames`), so the font shorthand's longhand list holds `font-width` and `index(p.Longhands, "font-stretch")` is -1. The value is silently dropped and font-width is reset to initial.

**Trigger:** `Registry.Expand("font", "condensed 12px serif")`, or any stylesheet `p{font: condensed 12px serif}` (cascade then reports `font-stretch`/`font-width` = normal).

**Impact:** Wrong computed font-width for every font shorthand that names a width keyword.

**Suggested fix:** `set("font-width", val)` (or resolve the name through legacyNames in `set`).

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
// font's <font-width-css3> part (condensed, expanded, ...) is lost: the
// expander sets "font-stretch", but the font shorthand's longhand is
// font-width (font-stretch is a legacy alias), so the value is dropped
// and font-width is reset to initial.
func TestB4FontShorthandDropsWidth(t *testing.T) {
	r := Standard()
	p := r.Lookup("font")
	out, ok := r.Expand("font", css.ParseComponentValues("condensed 12px serif"))
	if !ok {
		t.Fatal("font: condensed 12px serif did not expand")
	}
	for i, l := range p.Longhands {
		if l == "font-width" || l == "font-stretch" {
			if got := css.Serialize(out[i]); got != "condensed" {
				t.Errorf("%s = %q, want \"condensed\"", l, got)
			}
			return
		}
	}
	t.Fatalf("font has no font-width longhand: %v", p.Longhands)
}
```
`go test -count=1 -run TestB4FontShorthandDropsWidth -v ./web/css/property` ->
```
zz_b4_web_test.go:23: font-width = "initial", want "condensed"
--- FAIL: TestB4FontShorthandDropsWidth (0.00s)
```

## WEB-3 (low, bug): web/css: calc() that evaluates to NaN in a color channel becomes "none" (missing) instead of 0

**What is wrong:** `component` (web/css/color.go:537-565, the `case Function:` branch) returns `m.Eval`'s value as is. A NaN result is a missing component in `Color` (color.go:13), so `oklch(calc(NaN) 0.1 0)` serializes as `oklch(none 0.1 0)` and color-mix() takes the other color's channel. CSS Values 4 10.12 censors a top-level calculation's NaN to 0. rgb() happens to give 0 (legacyByte), the other functions do not.

**Trigger:** `color-mix(in oklch, oklch(calc(NaN) 0.1 0), white)` gives oklch(1 0.05 0) (white) instead of oklch(0.5 0.05 0); `color-mix(in hsl, hsl(calc(NaN) 50% 50%), hsl(120 50% 50%))` gives green instead of yellow; `lab(50 calc(NaN) 10)` -> `lab(50 none 10)`.

**Impact:** Wrong colors and serialization for stylesheet input using calc() that hits NaN (e.g. 0/0, or a relative color whose channel math gives NaN).

**Suggested fix:** In `component`, map a NaN math result to 0 before returning it (and likewise in parseAlpha's path); keep NaN only for the `none` keyword.

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
func resolveColor(t *testing.T, s string) Color {
	t.Helper()
	cv, err := ParseColorString(s)
	if err != nil {
		t.Fatalf("ParseColorString(%q): %v", s, err)
	}
	return cv.Resolve(&ColorContext{})
}

// A math function that produces NaN in a color component is censored to
// 0 (CSS Values 4, 10.12), but component() returns the NaN as is, and a
// NaN component means "none" (missing). color-mix() then takes the other
// color's value for it.
func TestB4ColorCalcNaNIsNotNone(t *testing.T) {
	for _, c := range [][2]string{
		{"oklch(calc(NaN) 0.1 0)", "oklch(0 0.1 0)"},
		{"color-mix(in oklch, oklch(calc(NaN) 0.1 0), white)", "color-mix(in oklch, oklch(0 0.1 0), white)"},
		{"color-mix(in hsl, hsl(calc(NaN) 50% 50%), hsl(120 50% 50%))", "color-mix(in hsl, hsl(0 50% 50%), hsl(120 50% 50%))"},
		{"lab(50 calc(NaN) 10)", "lab(50 0 10)"},
	} {
		got, want := resolveColor(t, c[0]), resolveColor(t, c[1])
		if got.String() != want.String() {
			t.Errorf("%s = %s, want %s (as %s)", c[0], got, want, c[1])
		}
	}
}
```
`go test -count=1 -run TestB4ColorCalcNaNIsNotNone -v ./web/css` ->
```
zz_b4_web_test.go:30: oklch(calc(NaN) 0.1 0) = oklch(none 0.1 0), want oklch(0 0.1 0)
zz_b4_web_test.go:30: color-mix(in oklch, oklch(calc(NaN) 0.1 0), white) = oklch(1 0.05 0), want oklch(0.5 0.05 0)
zz_b4_web_test.go:30: color-mix(in hsl, hsl(calc(NaN) 50% 50%), hsl(120 50% 50%)) = color(srgb 0.25 0.75 0.25), want color(srgb 0.75 0.75 0.25)
zz_b4_web_test.go:30: lab(50 calc(NaN) 10) = lab(50 none 10), want lab(50 0 10)
--- FAIL: TestB4ColorCalcNaNIsNotNone
```

## WEB-4 (low, bug): web/css: Color.SRGB/RGBA return NaN components for colors with huge or infinite channels (gamut mapping treats NaN as in gamut)

**What is wrong:** `Color.ToGamut` (web/css/color.go:106-169): when a component overflows on conversion (chroma 1e300, `calc(infinity)` in color(display-p3 ...)), the converted values are NaN. `inGamut` (color.go:117-124) uses `x < -0.000075 || x > 1.000075`, which is false for NaN, so NaN counts as in gamut; the bisection then keeps `lo = cur[1]` (color.go:153) and returns the initial `clipped`, whose `clip` (Max/Min) also passes NaN through. `SRGB()` documents components in [0, 1] but returns NaN; `RGBA()` then converts NaN to uint32 (implementation-defined in Go). The same input with srgb (`color(srgb 1e300 0 0)`) yields black instead of red.

**Trigger:** `oklch(0.5 1e300 0)`, `color(display-p3 calc(infinity) 0 0)`, `color(display-p3 1e300 0 0)` from any stylesheet, then `SRGB()`/`RGBA()`.

**Impact:** NaN or platform-dependent pixel values for hostile/degenerate CSS colors; callers that index or compare on them misbehave.

**Suggested fix:** Treat NaN as out of gamut in `inGamut`, clamp non-finite channels (calc(infinity) to the largest finite value, per CSS Values) before converting, and make `clip` map NaN to 0.

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
// Gamut mapping a color whose components overflow when converted (huge
// chroma, calc(infinity)) gives NaN sRGB components: SRGB documents
// components in [0, 1].
func TestB4ColorGamutMapNaN(t *testing.T) {
	for _, s := range []string{
		"oklch(0.5 1e300 0)",
		"color(display-p3 calc(infinity) 0 0)",
		"color(display-p3 1e300 0 0)",
	} {
		r, g, b, _ := resolveColor(t, s).SRGB()
		for _, v := range []float64{r, g, b} {
			if math.IsNaN(v) || v < 0 || v > 1 {
				t.Errorf("%s: SRGB() = %v %v %v, want components in [0, 1]", s, r, g, b)
				break
			}
		}
	}
}
```
`go test -count=1 -run TestB4ColorGamutMapNaN -v ./web/css` ->
```
zz_b4_web_test.go:47: oklch(0.5 1e300 0): SRGB() = NaN NaN NaN, want components in [0, 1]
zz_b4_web_test.go:47: color(display-p3 calc(infinity) 0 0): SRGB() = NaN NaN NaN, want components in [0, 1]
zz_b4_web_test.go:47: color(display-p3 1e300 0 0): SRGB() = NaN NaN NaN, want components in [0, 1]
--- FAIL: TestB4ColorGamutMapNaN
```

## WEB-5 (low, bug): web/html: Prescan misses the charset in a meta content attribute when a non-UTF-8 byte comes before it

**What is wrong:** `charsetFromContent` (web/html/encoding.go:250) finds "charset" with `strings.Index(strings.ToLower(s[i:]), "charset")` and uses that index in `s`. `strings.ToLower` turns every invalid UTF-8 byte into U+FFFD (3 bytes) and may change the length of other characters, so any non-UTF-8 byte before "charset" shifts the offset, the following '=' is not found and the encoding is missed (or a later "charset=" is misread). The prescan works on raw bytes, so legacy-encoded pages hit this (e.g. a windows-1252 NBSP 0xA0). Also used by the tree builder's meta handling (encoding.go:45).

**Trigger:** `<meta http-equiv="Content-Type" content="text/html;\xa0charset=utf-8">`: Prescan returns nil; browsers find UTF-8.

**Impact:** Wrong document encoding (mojibake) for pages whose meta content has a non-ASCII byte before charset.

**Suggested fix:** Search with an ASCII-only case-insensitive scan (lowercase only A-Z bytes, as `lowerByte` does) so offsets stay the same.

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
// charsetFromContent searches strings.ToLower(s[i:]) but uses the index
// it finds in s. ToLower turns each invalid UTF-8 byte into U+FFFD (3
// bytes), so a non-UTF-8 byte before "charset" shifts the offset and
// the declared encoding is missed.
func TestB4PrescanContentNonUTF8(t *testing.T) {
	b := []byte("<meta http-equiv=\"Content-Type\" content=\"text/html;\xa0charset=utf-8\">")
	if enc := Prescan(b); enc == nil || enc.Name() != "UTF-8" {
		name := "nil"
		if enc != nil {
			name = enc.Name()
		}
		t.Errorf("Prescan = %s, want UTF-8", name)
	}
	if label, ok := charsetFromContent("\xff\xffcharset=utf-8"); !ok || label != "utf-8" {
		t.Errorf("charsetFromContent = %q, %v; want \"utf-8\", true", label, ok)
	}
}
```
`go test -count=1 -run TestB4PrescanContentNonUTF8 -v ./web/html` ->
```
zz_b4_web_test.go:16: Prescan = nil, want UTF-8
zz_b4_web_test.go:19: charsetFromContent = "", false; want "utf-8", true
--- FAIL: TestB4PrescanContentNonUTF8
```

## WEB-6 (low, bug): web/css/cascade, web/css/media: Unicode case folding where HTML/CSS require ASCII case-insensitivity (rel="ſtylesheet", type="text/cſſ", darK)

**What is wrong:** HTML and CSS keywords compare ASCII case-insensitively, but several places use `strings.EqualFold`/`strings.ToLower`/`strings.Fields`, which also fold U+017F (long s) to "s" and U+212A (Kelvin sign) to "k" and split on Unicode spaces: `DocumentSheetsContext` `type` checks (web/css/cascade/html.go:52, :70) and `hasToken` for `rel` (html.go:150-153, EqualFold + strings.Fields); media keyword values (web/css/media/media.go:565 `strings.ToLower(t.Value)`), and the same pattern in feature names/units (media.go:195, :389, :460, :526). So `<style type="text/cſſ">` is applied, `<link rel="ſtylesheet">` is loaded, and `(prefers-color-scheme: darK)` parses as `dark` and matches; browsers ignore all three.

**Trigger:** The HTML/CSS shown above (see test).

**Impact:** Style sheets applied or loaded that browsers ignore and media queries that match when they should be invalid; a sanitizer or style-isolation layer that checks these with browser semantics can be bypassed in one direction.

**Suggested fix:** Use the packages' own ASCII helpers (asciiEqualFold / ASCII lowercasing like web/css's asciiLower) for keyword, type and rel comparisons, and split rel on ASCII whitespace only.

**Repro test** (package-internal, `zz_b4_web_test.go`):
```go
// HTML and CSS keywords compare ASCII case-insensitively, but
// strings.EqualFold and strings.ToLower also fold U+017F (long s) to
// "s" and U+212A (Kelvin sign) to "k".
func TestB4UnicodeCaseFold(t *testing.T) {
	doc := html.ParseString(`<style type="text/cſſ">p{color:red}</style><link rel="ſtylesheet" href="a.css"><p>x`)
	loads := 0
	ss := DocumentSheets(doc, "", func(u string) (*Sheet, error) { loads++; return NewSheet("", Author), nil })
	if len(ss) != 0 || loads != 0 {
		t.Errorf(`type="text/cſſ" and rel="ſtylesheet": %d sheets, %d loads; want 0, 0`, len(ss), loads)
	}
	if l := media.Parse("(prefers-color-scheme: darK)"); l.Match(&media.Env{ColorScheme: "dark"}) {
		t.Errorf(`"(prefers-color-scheme: darK)" parses as %q and matches a dark env`, l.String())
	}
}
```
`go test -count=1 -run TestB4UnicodeCaseFold -v ./web/css/cascade` ->
```
zz_b4_web_test.go:22: type="text/cſſ" and rel="ſtylesheet": 2 sheets, 1 loads; want 0, 0
zz_b4_web_test.go:25: "(prefers-color-scheme: darK)" parses as "(prefers-color-scheme: dark)" and matches a dark env
--- FAIL: TestB4UnicodeCaseFold
```

## Hunt 3 fix check

Copied all 7 hunt 3 repro tests in this area into the worktree and ran them (`go test -count=1 -run TestBugHunt ./<pkg>`): all PASS.
- web/css TestBugHuntMathSerializeRoundTrip (#243): PASS. Near-miss check: 200k random nested calc() expressions (+ - * / min max abs sign clamp, infinity/NaN/pi/e, mixed units) round-trip through Serialize with the same value and type (within 6-digit precision): no failure.
- web/html TestBugHuntPrescanCharsetAfterContent (#246), TestBugHuntNoscriptRenderMXSS (#247): PASS. Clone copies noscriptMarkup; createElement sets it for every parser-created noscript (incl. adoption agency). Near miss found in the same prescan code: WEB-5.
- web/css/cascade TestBugHuntNestedVarBomb (#242): PASS (needed a rename: the package now has its own countValues). Near miss found in the same file: WEB-1 (memo).
- web/css/selector TestBugHuntNthOfQuartic (#244), TestBugHuntNestedIsDescendant (#245): PASS. Reviewed memo.go (any/count caching is correct; memo is not used for anchored :has() matching, where the anchor would matter).
- storage/kv TestBugHuntSharedSubtreeScan (#248): PASS (removed helpers now duplicated in shared_subtree_test.go); scan returns CorruptError. Reasoned that repeated or unsorted branch children cannot make a leaf fit two kid ranges, so no remaining width amplification.

## Suspected / not filed
- `@supports at-rule(@container)` / `@scope` / `@starting-style` report true (supports.go knownAtRules) although the cascade ignores those rules (documented as not implemented in doc.go); left as is.
- web/html token.go piTargetState uses strings.EqualFold for "xml-stylesheet" (U+017F/U+212A fold); PIs are a non-standard extension, so not filed.
- `font: caption` (system fonts) does not expand: deliberate (expand.go comment).

## Coverage
Read: web/css/selector match.go + memo.go; web/css/cascade custom.go, supports.go, html.go; web/css/media eval.go and parseRange/parseValue; web/css/token.go; web/css/color.go (parse, gamut, String); web/css/math.go writeMath; web/css/property expand.go (generic/font); web/html encoding.go, render.go; web/sri/sri.go; web/fetch/headers.go (header rules); storage/kv #248 fix diff. Probed with tables: ~45 shorthand expansions, ~50 cascade cases (layers, !important, revert-layer, logical props, nesting, @media/@supports/@import/@namespace), ~30 selectors (:lang, :dir, :nth-*, :has, attribute case rules), ~25 hostile colors.
Not reached: web/html parse.go/token.go tree-construction details (html5lib suites in testdata), web/css/property syntax.go and match.go internals, web/css/colorspace.go matrices, web/origin, script/js/ast (types only).
