# Lead's merge notes (2026-12-09)

Text the lead pastes into PLAN.md (above the matroska reviewer notes) when the named branch merges. Delete each section once it is in PLAN.md.

## Reviewer notes: text/regex bounded by default (2026-12-09, branch fix/regex-default-limit)
- Zero-value meaning change, a deliberate v0.5.0 break listed in api-breaks.txt. Regexp.BacktrackLimit and SearchLimit: zero now means a default budget, DefaultBacktrackLimit (1<<22) and DefaultSearchLimit (1<<24), plus k steps per input code unit, where k is the compiled instruction count clamped to 64..1024 (unexported). Negative still means no limit (set both negative for the old behaviour, as the JS engine does). A positive value is used as given. FindAllStringSubmatchIndex shares one search budget across matches.
- App-visible: a match over budget returns ErrBacktrackLimit from ExecUTF16 and silently no match from the *String helpers, so don't use those as allow/deny filters on untrusted input. Worst case is about 1 s plus 4-60 s per MB of hostile input. text/highlight is unaffected.
- Measured: the tm-grammars corpus uses at most 1/640 of the budget; the largest legitimate test uses 1/2.
- Release note: "regex: a zero BacktrackLimit or SearchLimit now means a default budget that grows with input and pattern size instead of no limit; a negative value still means no limit."

Also on the regex merge: add a DECISIONS.md line that supersedes the ~10:40 AM CT regex line. `Unbounded` was removed; a negative limit means no limit; the per-input allowance is k steps per code unit, with k the compiled instruction count clamped to 64..1024 (unexported).
