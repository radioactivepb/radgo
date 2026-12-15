# Bug hunt 4: text/ and unicode/ (worker 06)

Model: Sonnet 5.5 (claude-sonnet-5-5). Base: main 99260141.

## Findings

### TEXT-1 (low, bug+security): text/highlight include cycle overflows the stack in Tokenize
text/highlight/rule.go:575-588 `Grammar.collect` recurses through include rules with no visited set; called from `scannerFor` (rule.go:604) on the first Tokenize. Triggers: root `{"include":"$self"}`, or `#a` -> `#b` -> `#a`. Fatal `stack overflow`, unrecoverable. Repro `TestB4IncludeCycleSelf`, `TestB4IncludeCycleMutual`. Fix: skip rules already on the current path.

### TEXT-2 (low, bug+security): capture with `$self` retokenizes its own text forever
text/highlight/tokenize.go:692 `handleCaptures` -> `tokenizeString` -> same rule matches the same text. `{"match":"(a+)","captures":{"1":{"patterns":[{"include":"$self"}]}}}` on "a" overflows the stack. Repro `TestB4CaptureSelf`. Fix: depth cap or same-range guard.

Command: `go test -count=1 -run 'TestB4(IncludeCycle|CaptureSelf)' ./text/highlight` (each ends in `fatal error: stack overflow`; run one at a time). Repro: repro-tests/text/highlight/zz_b4_text_test.go. JSON: findings/TEXT.json.

## Hunt 3 fix check
Copied all 9 zz_bughunt_test.go files (fts, highlight, hyphen, ocr, regex, spell, textenc, unicode/segment, unicode/bidi) into the worktree and ran every TestXxx in each (ocr needed a rename of a helper that now clashes with otsu_test.go). All pass: #259-#265 hold. Near misses checked: fts ParseQuery depth, highlight JSON/plist depth, hyphen pattern length, regex leadLoop/possess (see differential below).

## Checked, no bug found (tests kept only as scratch, not filed)
- regex: 200k random patterns (classes, anchors, \b, lazy/greedy, counted loops, i flag, u flag) vs stdlib regexp on first-match span; 150k nested-loop patterns with a/b alphabet (targets leadLoop/possessification) vs stdlib; 60 ES facts (case folding in u/non-u/v modes, lookbehind, backrefs, set ops, line terminators). Differences found were all the ES empty-iteration rule (spec-correct in radlib).
- bidi: 300k random strings x 3 directions, VisualRuns tile the line, LineLevels order is a permutation.
- norm: 300k random strings (invalid bytes, Hangul, Indic, Tibetan, non-starters): idempotent, IsNormal consistent, NFC(NFD)=NFC, Bytes/Append agree.
- segment: grapheme/word/sentence tile the input, string and []byte agree, GraphemeState agrees with FirstGrapheme on 300k strings. linebreak: Breaks increasing, end at len, Segments tile.
- textenc: all encodings, random bytes: chunked, one-byte reader and one-shot decode agree; no invalid UTF-8 output; encoders do not panic on invalid UTF-8. Round trip differences (EUC-JP/Shift_JIS yen, overline, U+2212, ISO-2022-JP halfwidth katakana) are the WHATWG encoder mappings.
- buffer: model-based fuzz (insert/delete/replace/apply/undo/redo/MergeTyping, marks, line/Index/LastIndex) and NextGrapheme/PrevGrapheme across 4 KB pieces vs segment: clean.
- fuzzy: match iff subsequence, positions sorted and on rune starts, AppendSpans valid, greedy mode agrees. spell/hyphen: long words bounded and near linear. highlight: empty begin/end, while, backrefs, (a+)+$ finish fast.

## Suspected (not confirmed, not filed)
- text/buffer: `Pos(off)` for an offset between "\r" and "\n" returns a column past `LineEnd`, so `Offset(Pos(off))` returns off-1. Documented clamp, caret placement only.
- text/fuzzy: `WithinDistance` and `Options.Extended` are documented stubs (error), not bugs.
