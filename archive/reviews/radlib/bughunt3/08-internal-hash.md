# Bug hunt 08: internal/ and hash/ (radlib-go main @ 25ea1cab)

Note: nearly all of internal/sketch is unimplemented API stubs (panic or ErrUnsupported); only the few real functions were reviewed. Not importable by users (internal).

### VirtualClock.Advance moves the clock backwards when a callback calls Advance
- Package/file:line: internal/sketch/web/eventloop/clock.go:153-170 (final `c.now = end`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: Advance releases the lock while running callbacks. If a callback (or another goroutine) advances the clock further, the outer Advance ends with `c.now = end` unconditionally, setting Now() back to the smaller end time, so time goes backwards and later callbacks registered relative to Now() are mis-timed.
- Repro: file internal/sketch/web/eventloop/zz_bughunt_test.go
```go
func TestBHNestedAdvance(t *testing.T) {
	t0 := time.Unix(1000, 0)
	c := NewVirtualClock(t0)
	c.AfterFunc(5*time.Second, func() { c.Advance(100 * time.Second) })
	c.Advance(10 * time.Second)
	if got := c.Now().Sub(t0); got < 105*time.Second {
		t.Fatalf("clock went backwards: now = t0+%v, want >= 105s", got)
	}
}
```
  `go test -count=1 -run TestBHNestedAdvance ./internal/sketch/web/eventloop` -> FAIL: now = t0+10s, want >= 105s.
- Suggested fix: only assign `c.now = end` if `end.After(c.now)`.

### Unit.MulDiv returns 0 instead of saturating when the rounded quotient wraps uint64
- Package/file:line: internal/sketch/web/layout/unit.go:~75-80 (`q++` after Div64)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: The doc says any int64 n and d work and results saturate. When the exact quotient is 2^64-1 with a remainder >= d/2, `q++` wraps to 0 before the `q > MaxUnit` check, so the result is 0 instead of MaxUnit/MinUnit. Needs the 128-bit product to be huge, so only extreme n.
- Repro: internal/sketch/web/layout/zz_bughunt_test.go
```go
func TestBHMulDivWrap(t *testing.T) {
	got := Unit(31).MulDiv(1190112520884487201, 2) // 31*n = 2^65-1
	if got != MaxUnit { t.Fatalf("MulDiv = %d, want MaxUnit", got) }
}
```
  `go test -count=1 -run TestBHMulDivWrap ./internal/sketch/web/layout` -> FAIL: MulDiv = 0.
- Suggested fix: check `q >= MaxUint64` (or compare q to MaxUnit) before incrementing.

## Coverage
- Read closely, no bug found: hash/xxhash (xxhash.go, xxh3.go; tested one-shot vs streaming for XXH32/64/3/128 over lengths 0-3000, random chunking, 3 seeds, repeated Sum and Reset: all agree), internal/utf8g (3M-case differential vs unicode/utf8: identical), internal/deadline (-race stress: clean), internal/lzmaopt, internal/ppmdopt, internal/errs, internal/rtable and internal/ucd (generator-time only, trusted input), internal/testutil.
- Skimmed: internal/sketch. About 95% of it is unimplemented API stubs (panic or errors.ErrUnsupported), so there is nothing to test. Reviewed the real code only: eventloop VirtualClock and PriorityPolicy, layout Unit, httpencoding Limits/ParseCodings, wpt Expect/Fuzzy, dom Limits, diff Script, glob Match wrapper. Two findings above.
- Skimmed: internal/apicompat (allow.go, untar, git archive; tar extraction skips symlinks and ../ paths; no issue found), internal/docgen/fixmd (markdown post-processor, nothing security relevant).
- Not reached: internal/interop (Python scripts and a separate pion module), internal/cldr/fetch.sh, apicompat diff.go/api.go type comparison logic.
- Test files left in the worktree: hash/xxhash, internal/utf8g, internal/deadline (passing), internal/sketch/web/eventloop and internal/sketch/web/layout (failing, as the repros), all named zz_bughunt_test.go.
