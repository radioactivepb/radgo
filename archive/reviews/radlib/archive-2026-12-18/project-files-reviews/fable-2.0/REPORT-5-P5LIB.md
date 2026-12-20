# Pass 5, area P5LIB (radlib-go v2 6a2be7a2)

Reviewer: Claude Opus 5.5 (medium effort), 2026-12-17. Read-only; worktree removed after the run.

## Findings (CONFIRMED)

### P5LIB-1 (medium, bug, security): text/hyphen: ParsePatterns and ParseTeX panic on a pattern letter whose lowercase changes UTF-8 length (U+212A)

**File:** text/hyphen/tex.go:41-60 (ParsePatterns), reached from ParseTeX and Open of a .tex file.

**What is wrong:** `digits` is built per byte of the token *before* lowercasing, then the letters are lowered with `strings.ToLower` (tex.go:52). When lowercasing changes the UTF-8 length (U+212A KELVIN SIGN, 3 bytes, lowers to "k"; also U+2126 OHM, U+0130), `len(digits) != len(letters)+1`, and the prefix merge `m[a+t] = max(m[a+t], dg)` (tex.go:101) indexes past `m` (len e+1).

**Trigger:** `ParsePatterns("1\u212a2", "", 0, 0)` or `ParseTeX([]byte("\\patterns{a1\u212a}"))`; any hyph-utf8-style file containing such a letter passed to Open.

**Impact:** runtime panic (index out of range) on untrusted pattern input; the package documents loading TeX pattern files.

**Fix:** lowercase per rune while splitting the token (emit digits per byte of the *lowered* rune), or build digits after lowering: e.g. iterate runes, `lr := unicode.ToLower(r)`, append its UTF-8 bytes to letters and one '0' per byte to digits. Add the repro as a regression test.

**Repro** (repro-tests/radlib-go/text/hyphen/zz_p5_p5lib_test.go):
```go
package hyphen

import "testing"

// P5LIB-1: a pattern letter whose lowercase has a different UTF-8 length
// (U+212A KELVIN SIGN lowers to "k") panics ParsePatterns and ParseTeX.
func TestFableP5LibKelvinPattern(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func() error
	}{
		{"ParsePatterns", func() error { _, err := ParsePatterns("1\u212a2", "", 0, 0); return err }},
		{"ParseTeX", func() error { _, err := ParseTeX([]byte("\\patterns{a1\u212a}")); return err }},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s panicked: %v", c.name, r)
				}
			}()
			_ = c.run()
		}()
	}
}
```
```
$ go test -count=1 -run TestFableP5Lib ./text/hyphen
--- FAIL: TestFableP5LibKelvinPattern (0.00s)
    zz_p5_p5lib_test.go:18: ParsePatterns panicked: runtime error: index out of range [2] with length 2
    zz_p5_p5lib_test.go:18: ParseTeX panicked: runtime error: index out of range [3] with length 3
FAIL
```


### P5LIB-2 (medium, bug, security): text/spell: COMPOUNDRULE matching is exponential in starred terms and not charged to the work budget (Check hangs on a hostile .aff)

**File:** text/spell/compound.go:154-280 (defcpdCheck), called from compoundCheck (compound.go:403-404, 522, 573).

**What is wrong:** COMPOUNDRULE matching backtracks over `*`/`?` terms (btinfo) without charging `ctx.budget`; only the outer compoundCheck loop spends (compound.go:347). The backtracking is exponential in the number of starred terms, so one budget step can cost seconds. The package doc (doc.go: "this package bounds the work instead [of time]") and checkBudget (check.go:24-27, "standing in for Hunspell's 250 ms time limit") promise a bound that does not hold.

**Trigger:** a .aff with `COMPOUNDMIN 1` and `COMPOUNDRULE A*A*A*A*A*A*A*A*B`, .dic `a/A`, `b/B`; `Check(strings.Repeat("a",40)+"c")`. Measured on this box: 2 stars 0.5 ms, 4 stars 15 ms, 6 stars 0.95 s, 8 stars 28.4 s (each 2 stars x30-60). `A*B*A*B*A*` alone costs 2.4-2.8 s on a 99-letter word.

**Impact:** CPU DoS from a hostile or user-supplied dictionary (Open/Load of a downloaded .aff, personal dictionaries in editors); Check/Misspellings on ordinary text hang a goroutine for minutes to hours.

**Fix:** pass the ctx into defcpdCheck and `c.spend(1)` per backtracking step (return false when the budget is gone), or memoize (pp, wp) states so matching is polynomial; keep the existing results for Hunspell's test suite.

**Repro** (repro-tests/radlib-go/text/spell/zz_p5_p5lib_test.go):
```go
package spell

import (
	"strings"
	"testing"
	"time"
)

// P5LIB-2: COMPOUNDRULE matching (defcpdCheck) is not charged to the
// work budget and backtracks exponentially in the number of "*" terms:
// one Check of a 41-letter word takes ~1 s with 6 stars, ~28 s with 8.
func TestFableP5LibCompoundRuleStars(t *testing.T) {
	aff := "SET UTF-8\nCOMPOUNDMIN 1\nCOMPOUNDRULE 1\nCOMPOUNDRULE " + strings.Repeat("A*", 8) + "B\n"
	d, err := Load([]byte(aff), []byte("2\na/A\nb/B\n"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan time.Duration, 1)
	go func() {
		t0 := time.Now()
		d.Check(strings.Repeat("a", 40) + "c")
		done <- time.Since(t0)
	}()
	select {
	case el := <-done:
		if el > 2*time.Second {
			t.Fatalf("Check took %v; want well under 1 s (bounded work)", el)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Check still running after 10 s")
	}
}
```
```
$ go test -count=1 -run TestFableP5Lib ./text/spell
--- FAIL: TestFableP5LibCompoundRuleStars (10.01s)
    zz_p5_p5lib_test.go:30: Check still running after 10 s
FAIL
```


### P5LIB-3 (low, bug): intl/displaynames: Of does not case-canonicalize region, script, calendar and currency codes as ECMA-402 and V8 do

**File:** intl/displaynames/displaynames.go:141-175 (Of), 266-300 (regionName, scriptName), 306-318 (currency).

**What is wrong:** the package doc promises results "as ECMA-402 Intl.DisplayNames does in V8". ECMA-402 Intl.DisplayNames.prototype.of canonicalizes the code first (CanonicalCodeForDisplayNames: region and currency ASCII-uppercase, script title case, calendar lowercase) and V8 does the same (ICU Locale uppercases the region). Of looks the raw code up, so a lowercase region or script, or an uppercase calendar, gets no name, and fallback "code" returns the non-canonical code.

**Trigger:** `New("en", Options{Type:"region"}).Of("us")` returns "us" (V8: "United States"); script "latn" -> "latn" (V8: "Latin"); calendar "GREGORY" -> "GREGORY" (V8: "Gregorian Calendar"); currency "xyz" -> "xyz" (V8: "XYZ"); with Fallback "none" these return ok=false where V8 returns a name.

**Impact:** wrong output; the documented V8 parity is not kept.

**Fix:** in Of, after validation, canonicalize: region `strings.ToUpper`, script first letter upper and rest lower, calendar `strings.ToLower`, currency `strings.ToUpper` (also for the fallback name).

**Repro** (repro-tests/radlib-go/intl/displaynames/zz_p5_p5lib_test.go):
```go
package displaynames

import "testing"

// P5LIB-3: codes are not case-canonicalized as ECMA-402
// (CanonicalCodeForDisplayNames) and V8 do: region and currency upper,
// script title case, calendar lower.
func TestFableP5LibCodeCase(t *testing.T) {
	for _, c := range []struct{ typ, code, want string }{
		{"region", "us", "United States"},
		{"region", "uk", "United Kingdom"},
		{"script", "latn", "Latin"},
		{"calendar", "GREGORY", "Gregorian Calendar"},
		{"currency", "xyz", "XYZ"}, // fallback "code" returns the canonical code
	} {
		d, err := New("en", Options{Type: c.typ})
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := d.Of(c.code)
		if err != nil || got != c.want {
			t.Errorf("%s Of(%q) = %q, %v; want %q", c.typ, c.code, got, err, c.want)
		}
	}
}
```
```
$ go test -count=1 -run TestFableP5Lib ./intl/displaynames
--- FAIL: TestFableP5LibCodeCase (0.12s)
    zz_p5_p5lib_test.go:22: region Of("us") = "us", <nil>; want "United States"
    zz_p5_p5lib_test.go:22: region Of("uk") = "uk", <nil>; want "United Kingdom"
    zz_p5_p5lib_test.go:22: script Of("latn") = "latn", <nil>; want "Latin"
    zz_p5_p5lib_test.go:22: calendar Of("GREGORY") = "GREGORY", <nil>; want "Gregorian Calendar"
    zz_p5_p5lib_test.go:22: currency Of("xyz") = "xyz", <nil>; want "XYZ"
FAIL
```


## Suspected (not confirmed, not in JSON)

- web/css/media: `(min-width: -1px)` parses and matches true; MQ4 and Chromium treat negative lengths in width features as invalid (`not all`). Not checked against a browser here.
- intl/displaynames is the only place checked against V8 by reasoning, not by a run (no node/Chrome in the box); P5LIB-3 cites the ECMA-402 algorithm, which settles it.
- encoding/terminfo parseExt: name offsets count from the furthest value end (max), ncurses from the last set value; equal for tic output, may differ for hand-made files. Not traced in ncurses source.

## Coverage

| Area | Depth |
|---|---|
| archive/squashfs (577 lines, writer only) | read fully: on-disk layout of inodes (basic/extended file and dir), dir headers (256 entries, int16 inode deltas, one metadata block), metadata blocks, id table, superblock, error paths. No finding. Package tests pass. |
| text/hyphen engine.go, load.go, dict.go, tex.go (ParsePatterns) | engine.go and load.go read fully (fallback chain acyclic, prep/hyphens bounds, compound work budget), dict.go Hyphenate/Open/texInputs read, tex.go ParsePatterns read: P5LIB-1. |
| text/spell | check.go entry, aff.go table parsing and allocation caps, dic.go loadDic, affix.go budget, suggest.go budgets/replchars/sugCheckword, ngram.go root scan and lcsLen, compound.go cpdrep/cpdwordpair/defcpd read; hostile-dictionary timing probes (1-letter compounds, COMPOUNDRULE, TRY of 3000 chars, 300 chained PFX/SFX with continuation classes, 40 BREAK patterns, expanding ICONV/OCONV): P5LIB-2; others stay under ~0.7 s. phonet.go, charset.go, suggest_top.go only skimmed. |
| text/regex | regex.go (limits, exec, FindAll budget and result limit) read; compile.go/vm.go skimmed (counters, no repeat expansion); compile and match probes (v-flag set ops x2000, \\q strings x5000, 100k nesting, lookbehind chains, 20k \\p{L} /ui, [\\s\\S]{30000}x /i on 160 KB). All bounded; the last takes 4.7 s to ErrBacktrackLimit, consistent with the documented per-unit budget (k=1024 steps per code unit), not reported. parse.go, onig.go, possess.go, prefilter.go, charset.go not read line by line. |
| intl/displaynames | displaynames.go read (options, region/script/currency/calendar/dateTimeField paths; language composition skimmed): P5LIB-3. |
| web/css (core) | math.go Eval and every function (round/mod/rem infinities, clamp, NaN) checked against CSS Values 4; parse.go nesting guard; deep-nesting probes (200k a{, @media, (, f(, [) all fast; color-mix x2000, calc/min x5000, rgb(from) x3000 fine); color spot checks (hsl/hwb/lab/lch/oklab clamps, alpha clamp, none). token.go, serialize.go, colorspace.go, colormix.go not read line by line (fuzzed in earlier passes). |
| web/css/selector | match.go and memo.go read fully (combinators, :has, nth-of memo); probes: nested :has rejected at parse, 3-level nth-of over 2000 siblings 1.1 s (quadratic, documented). No finding. |
| web/css/media | eval probes (ranges, ratios incl. 1/0 and 0/0, calc, units, not/only): one suspected item above. media.go parser not read. |
| web/css/cascade (minus custom.go) | supports.go read (linear re-parse, depth bounded). sheet.go, style.go, cascade.go, html.go, logical.go, ua.go not read line by line. |
| web/css/property (minus syntax.go, match.go) | not read (generated data.go, expand.go, registry.go); package tests only. |
| encoding/desktopentry | SplitExec, QuoteExec, QuoteArgs, Expand read (no shell, field codes). No finding. |
| encoding/terminfo | binary parse and extended section read: allocations guarded by fits(), offsets checked. One suspected item. |
| encoding/cbor, ics, ini, plist, sqlite, toml, urilist, vcard, yaml | not read line by line in this pass (grep of size-driven allocations only; all fuzzed in pass 3). |
| archive/ internal packages | none exist at 6a2be7a2. |

Spot-check of earlier fixes: `go test -count=1` on text/hyphen/..., text/spell, text/regex, web/css/..., intl/displaynames, archive/squashfs all pass at 6a2be7a2 (b4_regress tests included).

Not done: no fuzzing beyond probes, no -race (no goroutines in these packages), no 386 or Windows/macOS runs.
