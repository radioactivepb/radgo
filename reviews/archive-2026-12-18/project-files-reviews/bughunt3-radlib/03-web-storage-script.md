# Bug hunt findings: web/, storage/, script/ (radlib-go main @ 25ea1cab, worktree ~/work/wt-3)

### var() nested inside a function or block bypasses the substitution bound: exponential CPU from a 1.2 KB stylesheet
- Package/file:line: web/css/cascade/custom.go:319-361 (`subst`: the `*n += len(val)` / `s.copied += len(val)` accounting), consumer web/css/cascade/style.go:510 (`s.c.reg.Valid` -> `property.HasVar`)
- Severity: high (DoS on untrusted CSS; the package explicitly defends against billion-laughs)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `maxSubstituted` and `maxCopied` count only the top-level component values a var() reference returns (`len(val)`), not the values nested in their `Children`. When the reference sits inside a function or block (`--aN: f(var(--aN-1) var(--aN-1))`), each level adds 2 to the count while the shared tree doubles, so 40 declarations build a value of 2^40 logical nodes with every limit satisfied. The existing TestHostileVar only covers top-level doubling. Any later full walk of the value is exponential: `Style.Value("width")` hangs in `property.HasVar` (pprof: 70% HasVar, 25% strings.ToLower), and `Style.Custom` hands callers a value that `css.Serialize` can never finish.
- Repro: `~/work/wt-3/web/css/cascade/zz_bughunt_test.go`
```go
func TestBugHuntNestedVarBomb(t *testing.T) {
	const levels = 40
	var b strings.Builder
	b.WriteString("p{--a0:x;")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "--a%d:f(var(--a%d) var(--a%d));", i, i-1, i-1)
	}
	fmt.Fprintf(&b, "width:var(--a%d)}", levels)
	c := New(nil)
	c.Add(NewSheet(b.String(), Author))
	done := make(chan struct{})
	go func() {
		for n, s := range c.StyleDocument(html.ParseString("<p>x")) {
			if n.Data == "p" {
				v, _ := s.Custom("--a20")
				t.Logf("--a20 has %d top-level values but %d nodes", len(v), countValues(v))
				s.Value("width")
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("Style.Value(\"width\") still running after 10 s on a %d-byte sheet", b.Len())
	}
}
// countValues counts a value tree's nodes recursively.
```
  `go test -count=1 -run TestBugHuntNestedVarBomb -v ./web/css/cascade` ->
  `--a20 has 1 top-level values but 3145726 nodes` / `Style.Value("width") still running after 10 s on a 1237-byte sheet` / FAIL. Timing at levels 20/22/24/26: 11 ms / 88 ms / 342 ms / ~4 s (x2 per level).
- Suggested fix: count the full node size of each substituted value (cache a per-custom-property node count when it is computed, so the check is O(1)) and add that to `*n` and `s.copied` instead of `len(val)`.

### css.Math.Serialize changes the value: product under "/" loses its parentheses, and infinite dimensions lose their unit
- Package/file:line: web/css/math.go:881-945 (`writeMath`, case '*' ignores `nested`), web/css/math.go:17-27 (`Quantity.String` drops the unit for +/-infinity and NaN) reached from `simplify` (math.go:783-788, 819-822)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: (1) `writeMath` writes a product as `a * b` with no parentheses even when it is the child of an Invert node, so `calc(1px * 1px / (1px * 1px))` (value 1) serializes as `calc(1px * 1px / 1px * 1px)` (type px^2, Eval fails with ErrMathType). CSS Values 4 10.12 parenthesizes nested Product nodes. (2) `simplify` folds `1px / 0` into `Quantity{+Inf, "px"}` and `Quantity.String` prints that as plain `infinity`, so `calc(1px / 0)` (a length) serializes as `calc(infinity)` (a number); the spec form is `calc(infinity * 1px)`. Serialize is the "specified form" (used by web/css/media, media.go:716), so a round trip through it changes the value or its type.
- Repro: `~/work/wt-3/web/css/zz_bughunt_test.go`
```go
func mathOf(t *testing.T, src string) *Math {
	t.Helper()
	vs := ParseComponentValues(src)
	m, err := ParseMath(vs[0])
	if err != nil {
		t.Fatalf("ParseMath(%q): %v", src, err)
	}
	return m
}

func TestBugHuntMathSerializeRoundTrip(t *testing.T) {
	for _, src := range []string{
		"calc(1px * 1px / (1px * 1px))",
		"calc(8px / (2 * 1em))",
		"calc(1px / 0)",
		"calc(-1px / 0)",
	} {
		m := mathOf(t, src)
		env := &MathEnv{Length: func(v float64, u string) (float64, bool) { return v * 16, true }}
		want, werr := m.Eval(env)
		ser := m.Serialize()
		got, gerr := mathOf(t, ser).Eval(env)
		same := werr == gerr && got.Unit == want.Unit && (got.Value == want.Value || math.IsNaN(got.Value) && math.IsNaN(want.Value))
		if !same {
			t.Errorf("%s = %v (%v); Serialize() = %s = %v (%v)", src, want, werr, ser, got, gerr)
		}
	}
}
```
  `go test -count=1 -run TestBugHuntMathSerializeRoundTrip -v ./web/css` ->
```
calc(1px * 1px / (1px * 1px)) = 1 (<nil>); Serialize() = calc(1px * 1px / 1px * 1px) = 0 (css: math function type mismatch)
calc(1px / 0) = infinity (<nil>); Serialize() = calc(infinity) = infinity (<nil>)      [unit px vs ""]
calc(-1px / 0) = -infinity (<nil>); Serialize() = calc(-infinity) = -infinity (<nil>)  [unit px vs ""]
```
- Suggested fix: in `writeMath` wrap a '*' node in parentheses when `nested` is true (as '+' does); in `writeMath` case 'q' write a non-finite dimension as `infinity * 1px` / `NaN * 1px` (and keep `Quantity.String` for numbers), or stop `simplify` folding to a non-finite dimension.

### Nested :nth-child(... of S) makes matching cost siblings^4: a 1.2 KB document takes 4 s, 6 KB about 40 minutes
- Package/file:line: web/css/selector/match.go:532-558 (`matchNth`, uncached), bound in web/css/selector/selector.go:195-197 (`maxNthDepth = 3`)
- Severity: medium (DoS from an untrusted stylesheet or querySelectorAll string on a small document; same matcher runs in web/css/cascade for every element)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `matchNth` counts the preceding siblings that match S by matching S against each of them, and S may itself be `:nth-child(... of S')`. With the 3 levels `maxNthDepth` allows, matching one element costs siblings^3 and querying all siblings siblings^4. The package doc (doc.go "Matching") promises at most "the square of its size" for :has() and :nth-child(of S), and the cap comment accepts "siblings^depth" without noting that depth 3 is already a DoS: each doubling of the sibling count costs x14.
- Repro: `~/work/wt-3/web/css/selector/zz_bughunt_test.go`
```go
func TestBugHuntNthOfQuartic(t *testing.T) {
	sel := ":nth-child(odd of :nth-child(odd of :nth-child(odd of p)))"
	var prev time.Duration
	for _, n := range []int{50, 100, 200, 400} {
		doc := html.ParseString("<body>" + strings.Repeat("<p>", n))
		t0 := time.Now()
		got, err := QueryAll(doc, sel)
		if err != nil {
			t.Fatal(err)
		}
		d := time.Since(t0)
		t.Logf("%d siblings (%d bytes): %d matches in %v (x%.1f)", n, 6+3*n, len(got), d, float64(d)/float64(prev))
		prev = d
	}
}
```
  `go test -count=1 -run TestBugHuntNthOfQuartic -v ./web/css/selector` ->
```
50 siblings (156 bytes): 7 matches in 2.584412ms
100 siblings (306 bytes): 13 matches in 21.564255ms (x8.3)
200 siblings (606 bytes): 25 matches in 291.467347ms (x13.5)
400 siblings (1206 bytes): 50 matches in 4.175932794s (x14.3)
```
  (x16 per doubling = quartic; 2,000 `<p>` would take ~40 minutes.)
- Suggested fix: memoize "does sibling x match S" per (Simple, parent) during one match/query (or compute sibling indices for S in one pass over the parent's children), which makes each level linear; failing that, lower maxNthDepth to 1 and fix the doc's cost statement.

### Nested :is()/:where()/:not() with descendant combinators: matching costs depth^levels (43-byte selector, 1 KB document, 52 s)
- Package/file:line: web/css/selector/match.go:170-190 (Descendant loop) with match.go:302-309 (`matchAny` returns bool, so a nested list's failAll is lost)
- Severity: high (DoS from an untrusted stylesheet or selector on a tiny document; web/css/cascade matches every rule against every element; the default html MaxDepth of 512 allows deep trees)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: The WebKit-style `failAll` early exit only works within one Complex. Inside `:is(X div)`, the compound `:is(...)` is a simple selector whose `matchAny` returns plain false, so the outer Descendant loop treats each failure as `failLocal` and retries every ancestor, which again rescans all of its ancestors for the inner `:is`. k nested levels cost depth^k per element (depth^(k+1) per query). Selectors nest to depth 64, so `:is(:is(...(section div)... div) div)` is unbounded in practice. The package doc says "descendant chains stay linear in the tree depth".
- Repro: `~/work/wt-3/web/css/selector/zz_bughunt_test.go`
```go
func TestBugHuntNestedIsDescendant(t *testing.T) {
	sel := "section"
	for k := 1; k <= 4; k++ {
		sel = ":is(" + sel + " div)"
	}
	t.Logf("selector %q (%d bytes)", sel, len(sel))
	var prev time.Duration
	for _, d := range []int{25, 50, 100, 200} {
		doc := html.ParseString(strings.Repeat("<div>", d))
		t0 := time.Now()
		got, err := QueryAll(doc, sel)
		if err != nil {
			t.Fatal(err)
		}
		el := time.Since(t0)
		t.Logf("depth %d: %d matches in %v (x%.1f)", d, len(got), el, float64(el)/float64(prev))
		prev = el
	}
}
```
  `go test -count=1 -run TestBugHuntNestedIsDescendant -v ./web/css/selector` ->
```
selector ":is(:is(:is(:is(section div) div) div) div)" (43 bytes)
depth 25: 0 matches in 6.804809ms
depth 50: 0 matches in 68.200679ms (x10.0)
depth 100: 0 matches in 1.76901107s (x25.9)
depth 200: 0 matches in 52.224161351s (x29.5)
```
  Each extra `:is(... div)` level multiplies by the depth again.
- Suggested fix: cache per (selector list, element) results during one match/query (Blink and WebKit use a per-match cache / bloom filter for ancestors), or let `matchAny` return the tri-state result so a nested failAll stops the outer loop; at minimum bound the number of nested selector lists that contain descendant combinators.

### html.Prescan: a charset attribute after content= overrides it and clears "need pragma"
- Package/file:line: web/html/encoding.go:107-110 (`case "charset"`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: HTML 13.2.3.2 (prescan, step "charset") sets charset and need pragma only "if charset is still null". The code always overwrites `charset` and sets `needPragma = 1`, so in `<meta content="text/html; charset=utf-8" charset="iso-8859-2">` the later charset attribute wins (spec: utf-8 if http-equiv is present, otherwise nothing because need pragma stays true). The page then decodes in a different encoding from browsers.
- Repro: `~/work/wt-3/web/html/zz_bughunt_test.go`
```go
func TestBugHuntPrescanCharsetAfterContent(t *testing.T) {
	b := []byte(`<meta content="text/html; charset=utf-8" charset="iso-8859-2">`)
	if enc := Prescan(b); enc != nil {
		t.Errorf("Prescan = %s, want nil (need pragma is true, no http-equiv)", enc.Name())
	}
	b = []byte(`<meta http-equiv="content-type" content="text/html; charset=utf-8" charset="iso-8859-2">`)
	if enc := Prescan(b); enc == nil || enc.Name() != "UTF-8" {
		name := "nil"
		if enc != nil {
			name = enc.Name()
		}
		t.Errorf("Prescan = %s, want UTF-8 (content came first)", name)
	}
}
```
  `go test -count=1 -run TestBugHuntPrescan -v ./web/html` -> `Prescan = ISO-8859-2, want nil` and `Prescan = ISO-8859-2, want UTF-8` / FAIL.
- Suggested fix: in `case "charset"`, only act when `charset == nil`.

### Render writes <noscript> text raw even for trees parsed with scripting disabled: mutation XSS
- Package/file:line: web/html/render.go:155-160 (`renderOpen`, TextNode case lists "noscript" unconditionally)
- Severity: medium (any sanitizer or filter built on this package that parses with `ScriptingDisabled: true`, the usual choice so noscript contents are inspected, and then re-serializes)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: HTML 13.3 serializes a text node raw when its parent is noscript only "if the scripting flag is enabled for the node". With scripting disabled, noscript contents are parsed as markup, so a text node inside it can hold a decoded `</noscript>` (written as `&lt;/noscript&gt;`). Render writes it unescaped, so the output closes the noscript and creates elements that were text in the parsed tree (in browsers with or without scripting).
- Repro: `~/work/wt-3/web/html/zz_bughunt_test.go`
```go
func TestBugHuntNoscriptRenderMXSS(t *testing.T) {
	p := Parser{ScriptingDisabled: true}
	doc := p.ParseString(`<body><noscript>&lt;/noscript&gt;&lt;img src=x onerror=alert(1)&gt;</noscript>`)
	if img := doc.Find(func(n *Node) bool { return n.IsHTML("img") }); img != nil {
		t.Fatal("setup: tree already has an img")
	}
	out := OuterHTML(doc)
	t.Logf("rendered: %s", out)
	again := ParseString(out) // scripting enabled, as in a browser
	if img := again.Find(func(n *Node) bool { return n.IsHTML("img") }); img != nil {
		t.Errorf("re-parsing Render output created <img %v>", img.Attr)
	}
}
```
  `go test -count=1 -run TestBugHuntNoscript -v ./web/html` ->
  `rendered: <html><head></head><body><noscript></noscript><img src=x onerror=alert(1)></noscript></body></html>` / `re-parsing Render output created <img [{  src x} {  onerror alert(1)}]>` / FAIL.
- Suggested fix: escape noscript text unless the tree was parsed with scripting enabled (record the flag on the Document node, or add a render option); escaping is always safe for a scripting-disabled tree. Same consideration for any programmatically built raw-text parent whose text contains `</`.

### storage/kv: a crafted 8-page file makes Scan run ~4 billion steps (shared subtrees are only detected by Check)
- Package/file:line: storage/kv/bucket.go:383-447 (`Cursor.Next/Prev` descend into `n.kids` with no visited or ordering check), storage/kv/page.go:150-195 (`decodeNode` accepts repeated child ids)
- Severity: low (needs a hostile, checksum-valid database file; ordinary corruption fails the CRC)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `maxDepth` (48) bounds the height of a walk but not its width, and nothing outside `Check` notices a page reachable twice. A branch page may list the same child up to ~250 times (4 KiB pages), so 4 stacked branch pages pointing at one leaf give 250^4 = 3.9e9 leaf visits for a 32 KiB file; Scan also returns the same key repeatedly and out of order, with no CorruptError. `DB.Check` does report it ("key beyond its range"), so callers that open untrusted files can defend themselves only by running Check first, which the docs do not say.
- Repro: `~/work/wt-3/storage/kv/zz_bughunt_test.go` (`TestBugHuntSharedSubtreeScan`: builds a DB with one key, appends 4 branch pages of 250 identical child ids each using the package's own `node.encode`, re-points the catalog entry and meta page, reopens ReadOnly and scans with a 10 s watchdog).
  `go test -count=1 -run TestBugHuntSharedSubtreeScan -v ./storage/kv` ->
```
Check: kv: bucket b: page 2 key beyond its range
Scan of a 8-page file still running after 10 s (250^4 leaf visits)
--- FAIL
```
- Suggested fix: make the cursor check key order between neighbouring separator keys and the child's first/last key on descend (a child whose keys fall outside [keys[i], keys[i+1]) is corrupt; this is what Check does), which also rules out repeated children because their key ranges cannot all match; or document that untrusted files must pass Check before use.

## Coverage

Read closely:
- storage/kv: db.go, tx.go, commit.go, bucket.go (Cursor), page.go, check.go, lock_unix.go, lock_windows.go (model test, snapshots and crash tests already strong; only the crafted-file DoS found)
- web/css/cascade/custom.go (var() substitution and its bounds), parts of style.go, cascade.go (Load/index/pseudoKey), sheet.go (@import)
- web/css/selector/match.go (combinators, :is/:not/:has, nth-child of S, attribute matching), selector.go nesting caps
- web/css/math.go (parse, eval, simplify, serialize), web/css/anb.go, web/css/serialize.go
- web/html/encoding.go (prescan), web/html/render.go, web/html/node.go mutation API, tokenizer PI states
- web/origin/origin.go (whole file), web/sri/sri.go, web/fetch/headers.go
- script/js/ast/wtf8.go, scope.go, token.go

Skimmed:
- web/css/property/match.go (step budget; measured per-property cost of 120 KB calc() values: worst 260 ms, no finding), web/css/color.go and colormix.go (depth caps), web/css/media/media.go (depth cap), web/fetch/fetch.go (types only; loader not written), web/html/parse.go (depth/AFE limits only), script/js/ast/ast.go (types only)

Fuzzed (90 s each, -parallel 1, no failures): web/html FuzzParse, web/css/cascade FuzzCascade, web/css/selector FuzzParse, web/css/media FuzzParse, web/css/property FuzzValid.

Not reached: web/html/token.go character-reference and tree-construction details beyond the above (html5lib-conformant per doc), web/css/token.go, web/css/parse.go, web/css/colorspace.go, web/css/property/expand.go and syntax.go, web/css/media/eval.go, web/css/cascade/logical.go, supports.go, html.go.

Repro tests live in ~/work/wt-3 as zz_bughunt_test.go in: storage/kv, web/css, web/css/cascade, web/css/selector, web/html.
