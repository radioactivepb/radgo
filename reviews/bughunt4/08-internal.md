# Bug hunt 4, 08 internal (radlib-go main 99260141)

## Findings

### INTERNAL-1 (medium, bug): apicompat does not report an exported interface gaining an unexported method
- internal/apicompat/diff.go typeDecl "interface" case and diffPkg; internal/apicompat/api.go addMembers (Sealed is only recorded).
- Wrong: sealing an interface (adding an unexported method) breaks all outside implementers; the checker emits nothing (not in doc.go Known gaps).
- Trigger: old `type I interface{ M() }`, new `type I interface{ M(); m() }`.
- Impact: the release gate exits 0 for a source-breaking change in a Stable package. Affected: every package checked by `go run ./internal/apicompat -only-breaks`.
- Evidence: `go test -count=1 -run TestB4 ./internal/apicompat` -> FAIL "no break reported; changes: []". Repro: repro-tests/internal/apicompat/zz_b4_internal_test.go plus fixture testdata/b4/{old,new}.
- Fix: emit a failing change when old interface is not Sealed and new one is.

## Hunt 3 fix check
Ran the 4 hunt 3 repros (internal/deadline, internal/utf8g, sketch/web/eventloop TestBHNestedAdvance, sketch/web/layout TestBHMulDivWrap): all pass. Near misses checked: VirtualClock.Advance/Stop/AfterFunc paths and Unit Floor/Ceil/Round/MulDiv/Px/Scale saturation: no further bug.

## Reviewed, no bug found
deadline, errs, lzmaopt, ppmdopt (Resolve/CheckProps bounds incl. 32-bit), utf8g, testutil (CheckGrowth/measure/MakeRemovable), apicompat allow.go/status.go/diff.go/load.go/api.go typeKey, sketch httpencoding ParseCodings/Limits, wpt Expect.Matches, layout unit.go, eventloop clock. rtable/ucd are generator-time only. Rest of internal/sketch is panic/unsupported stubs.

## Suspected (not confirmed)
- apicompat load.go `l.doc` keeps only the first file's package doc, while status.go (checkStatus) concatenates all files' docs. If a package's "Experimental:" line is in a later file than another file's package comment, the gate treats it as Stable (fails closed, i.e. reports breaks that should be experimental). Low.
- httpencoding.ParseCodings collects all tokens before the MaxCodings check (memory linear in header size only).
