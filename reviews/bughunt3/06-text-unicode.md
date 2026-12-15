# Bug hunt: text/ and unicode/ (wt-6)

### fts.ParseQuery overflows the goroutine stack on deeply nested parentheses (unrecoverable crash)
- Package/file:line: text/fts/query.go parsePrimary/parseOr/parseAnd/parseUnary (mutual recursion, no depth limit); also simplify, clone, and the evaluator recurse over the tree
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: The parser recurses once per "(" with no depth limit. The doc promises "every string is a valid query". A search-box string of a few MB of "(" exhausts the 1 GB Go stack, which is a fatal error (not a recoverable panic) and kills the whole process.
- Repro:
```go
func TestBHDeepParens(t *testing.T) {
	ParseQuery(strings.Repeat("(", 4_000_000) + "a")
}
```
`go test -count=1 -run TestBHDeepParens ./text/fts` -> `fatal error: stack overflow` (goroutine stack exceeds 1000000000-byte limit).
- Suggested fix: cap nesting depth in the parser (e.g. 100-1000) and treat deeper "(" as ordinary text/ignored.

### highlight.Registry.Add / ParseTheme: unbounded recursion on nested JSON or plist (fatal stack overflow)
- Package/file:line: text/highlight/raw.go jsonValue (~57), plistValue (~121), toRule (~273); theme.go ParseTheme uses the same decoders
- Severity: low (grammars and themes are usually trusted, but editors load user-supplied ones)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: jsonValue, plistValue and toRule recurse once per nesting level with no depth limit (encoding/json's Decoder.Token API does not limit depth). A few MB of "[" or "<array>" overflows the 1 GB stack, a fatal, unrecoverable error, instead of returning an error from Add/ParseTheme.
- Repro (text/highlight/zz_bughunt_test.go):
```go
func TestBHDeepJSONArr(t *testing.T) {
	r := NewRegistry()
	r.Add([]byte(`{"scopeName":"x","a":` + strings.Repeat(`[`, 8_000_000)))
}
func TestBHDeepPlist(t *testing.T) {
	r := NewRegistry()
	r.Add([]byte(`<plist><dict><key>scopeName</key><string>x</string><key>a</key>` + strings.Repeat(`<array>`, 3_000_000)))
}
// ParseTheme([]byte(`{"a":` + strings.Repeat("[", 8_000_000))) likewise
```
`go test -count=1 -run TestBHDeepJSONArr ./text/highlight` -> `fatal error: stack overflow` (same for the plist and theme variants).
- Suggested fix: pass a depth counter to jsonValue/plistValue/toRule and return an error past e.g. 1000.

### hyphen.ParsePatterns / ParseTeX: quadratic-to-cubic time and quadratic memory in pattern length
- Package/file:line: text/hyphen/tex.go ParsePatterns (prefix expansion loop, ~lines 55-85)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: The libhyphen path (Parse) skips lines over 98 bytes, but ParsePatterns/ParseTeX take any whitespace-separated token. For every pattern it loops over every prefix end e and every start a, does a map lookup of the substring (O(len) hash), and for each matching prefix allocates `bytes.Repeat('0', e+1)`. One token of n bytes therefore costs O(n^2) lookups (O(n^3) hashing) and O(n^2) memory. Hyphenation pattern files (.tex, hyph-utf8) are routinely downloaded from outside.
- Repro (text/hyphen/zz_bughunt_test.go):
```go
func TestBHLongPattern(t *testing.T) {
	for _, n := range []int{16000, 32000} {
		st := time.Now()
		ParsePatterns("a1 "+strings.Repeat("a", n), "", 2, 2)
		t.Log(n, time.Since(st))
	}
}
```
`go test -count=1 -v -run TestBHLongPattern ./text/hyphen` -> 16000: 4.1 s, 32000: 13.9 s (a 100 KB token would take minutes and several GB).
- Suggested fix: skip (with a warning) patterns longer than maxChars-2 letters, as the libhyphen path effectively does.

### text/regex: leading-loop skip (leadLoop) is applied to bounded loops, so leftmost matches are missed or the match is not found at all
- Package/file:line: text/regex/possess.go findLead (~line 211 `case nRepeat: if n.possessive && n.min >= 1`, and ~line 226 `n.subs[i+1].possessive` arm); used by vm.go:195
- Severity: high (wrong results from basic, common patterns such as `a{1,2}b`, no error reported)
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: leadLoop assumes "after an attempt from s fails with the loop having run to e, every attempt from s+1..e-1 runs to the same e and fails the same way", so the search resumes at e. That only holds for an unbounded loop (`C+`, `C*`). Automatic possessification also marks bounded loops (`a{1,2}`, `a{2,3}`, `a?` after a class char) possessive, and findLead does not check `max == -1`. For `a{1,2}b` on "aaab" the attempt at 0 fails with the loop at e=2, the search resumes at 2, and the match at 1 ("aab") is never tried: result [2 4] instead of [1 4]; for `a{2,3}b` on "aaaab" the result is no match at all.
- Repro (text/regex/zz_bughunt_test.go, TestBHPossessLeftmost):
```go
for _, c := range []struct{ pat, in string; want []int }{
	{"a{1,2}b", "aaab", []int{1, 4}},       // got [2 4]
	{"a{2,3}b", "aaaab", []int{1, 5}},      // got no match
	{"bb{1,2}c", "cbbbbc", []int{2, 6}},    // got no match
	{"[ab][ab]?c", "abacb", []int{1, 4}},   // got [2 4]
} {
	m := MustCompile(c.pat, "").FindStringIndex(c.in)
	if len(m) != 2 || m[0] != c.want[0] || m[1] != c.want[1] { t.Errorf(...) }
}
```
`go test -count=1 -run TestBHPossessLeftmost ./text/regex` -> 4 failures as annotated. Go's regexp and ECMAScript give the "want" values.
- Suggested fix: require `n.max == -1` in both arms of findLead (patch: ~/work/findings/06-regex-possess.patch, verified).

### text/regex: possessification of an inner loop ignores what may follow the enclosing counted loop
- Package/file:line: text/regex/possess.go possessify, `case nRepeat:` ~line 123 (`inner := then(firstOf(body, cx), follow)`)
- Severity: high (no match found where one exists, silently)
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: For a loop body, the set of characters that may follow the body is "the body's first set (another iteration) OR the follow of the loop (exit)". The code computes `then(first(body), follow)`, which is the first set of the sequence body+follow. When the body is not nullable that is just first(body), so the loop's exit follow is dropped. An optional or starred single character at the end of the body (`a?` in `(?:[^a]a?){2}`) is then judged to be followed only by `[^a]`, declared possessive, and never gives back its character when what follows the loop (`a`) needs it. Match is wrongly not found.
- Repro (same file, TestBHPossessInsideCountedLoop):
```go
{"(?:[^a]a?){2}a", "cda", []int{0, 3}},                    // got no match
{"(?:[^a]a?){2}[ab]", "dacdac", []int{2, 5}},              // got no match
{`^(.|\w(?:c[ab]{1,2})?.)[ab]?$`, "ccba", []int{0, 4}},    // got no match
```
`go test -count=1 -run TestBHPossessInsideCountedLoop ./text/regex` -> 3 failures.
- Suggested fix: use `unionFirst(firstOf(body, cx), follow)` as the body's follow (just `follow` when `max == 1`). Patch in ~/work/findings/06-regex-possess.patch. With both fixes, a differential fuzz against Go's regexp (200,000 random patterns of classes, quantifiers, alternation, non-capturing and capturing groups, anchors; harness kept at ~/work/wt-6/text/regex/zz_diff_test.go.keep, rename to .go to run) shows no remaining differences; before them it fails within the first few hundred patterns.

### ocr.Builtin / FindText: Otsu threshold uses int arithmetic that overflows on 32-bit platforms
- Package/file:line: text/ocr/builtin.go otsu (lines ~196 and ~211: `float64(i * hist[i])`, `float64(t * hist[t])`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test, GOARCH=386)
- What is wrong: `i * hist[i]` is an int product. With a 32-bit int it wraps once a gray level holds more than 2^31/255 (about 8.4 million) pixels, which a mostly white 3000x3000 scan does (DefaultMaxPixels is 2^27). The class means mF/mB and so the binarization threshold are then wrong, and OCR/line finding results differ from 64-bit platforms. (`acc*2 >= total` in newPage can also overflow for negative MaxPixels on images over 2^30 pixels.)
- Repro (text/ocr/zz_bughunt_test.go, TestBHOtsu32: compares otsu with an int64 copy over random histograms with ~5-9M pixels near white):
`GOARCH=386 go test -count=1 -run TestBHOtsu32 ./text/ocr` -> `hist 12: otsu = 197, want 7`; passes on amd64.
- Suggested fix: do the products in float64: `float64(i) * float64(hist[i])`.

### fts.Index.ReadFrom: stale sorted-term cache is invalidated after the lock is released, so a concurrent prefix/fuzzy Search can panic (nil pointer)
- Package/file:line: text/fts/persist.go ReadFrom (lines ~96-101: `ix.mu.Unlock()` then `ix.invalidateSorted()`); crash in text/fts/index.go postings.each via search.go expand
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: ReadFrom swaps in the new terms map under mu, unlocks, and only then clears `ix.sorted`. A Search (which holds mu for reading, and is documented as safe for concurrent use) that runs in that window takes the old sorted term list, looks the old terms up in the new map (`ix.terms[s]` is nil), and `postings.each` dereferences a nil *postings. Add and compact call invalidateSorted while holding the write lock; ReadFrom is the only caller that does not.
- Repro (text/fts/zz_bughunt_test.go, TestBHReadFromRace): load index A (terms "alphaword0..49"), start 3 goroutines looping `ix.Search(ParseQuery("alpha* OR beta* OR alphaw~1"), nil)`, and in the main goroutine alternate `ix.ReadFrom` of A and of a second index B (terms "betaword...") 20000 times.
`go test -count=1 -run TestBHReadFromRace ./text/fts` -> `panic: runtime error: invalid memory address or nil pointer dereference ... fts.(*postings).each ... search.go:304`.
- Suggested fix: call `ix.invalidateSorted()` before `ix.mu.Unlock()` in ReadFrom (and also reset `ix.sorted` there).

## Coverage
Method notes: besides reading, I ran differential tests of text/regex against Go's regexp (about 500k random patterns/inputs over ECMAScript flags i/m/s/u and Oniguruma mode; harness copies in ~/work/findings/06-harness/ and text/regex/zz_diff_test.go.keep), chunked-vs-whole and encode/decode round trips for every textenc encoding, a 90 s and a 150 s native fuzz of spell.Load (no crash; only fuzzer minimisation stalls), timing probes with adversarial inputs for bidi and segment, a GOARCH=386 run of the scoped packages' tests, and -race runs of highlight, fts, spell, fuzzy, buffer (all clean apart from the findings above).

- Read closely: text/buffer (buffer.go, tree.go, snapshot.go, mark.go), text/fts (index.go, query.go, persist.go, search.go partly), text/textenc (textenc.go, reader.go; handlers by differential testing only), text/hyphen (load.go, dict.go, tex.go), text/regex (possess.go, parse/prefilter by differential testing), unicode/norm (norm.go), unicode/bidi (bidi.go parts, resolve.go), unicode/linebreak (rules), unicode/segment (grapheme and word rules), text/highlight (raw.go, rule.go start), text/ocr (builtin.go newPage/otsu/components).
- Skimmed: text/spell (aff.go, dic.go, only via fuzzing and make() audit), text/fuzzy (rank.go), text/ocr (layout.go), text/highlight (tokenize.go, theme.go), unicode/width.
- Not reached: text/regex vm.go and onig.go internals (lookbehind, backreferences, case-folding of non-ASCII under i, subexpression calls: not differential-tested since Go's regexp lacks them), text/spell suggest/ngram/compound/phonet logic, text/fuzzy algo/fold/distance/stroke, text/highlight tokenize semantics, text/ocr windows.go and net.go, text/atom, generated tables.go files, buffer/nav.go, linebreak/segment sentence rules beyond timing probes.
