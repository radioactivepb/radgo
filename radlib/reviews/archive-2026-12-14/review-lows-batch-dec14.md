# Review: review-lows batch (Dec 14), reviewer Sonnet 5.5

| Branch | Base | Verdict |
|---|---|---|
| radlib-go fix/review-lows | main | APPROVE |
| radlib-go v2-review-lows | v2 | APPROVE (leap second judged acceptable; one nit) |
| radlib-go v2-win32-coinit | v2 | APPROVE (Windows runtime untested) |
| radui-go v2-review-lows | v2 | APPROVE (two nits) |
| radui-go docs/104-uia-design | main | APPROVE after my one-line fix (80e17e8) |

Worktrees: ~/work/wt/rv-lows-a..e (detached; e on local rv-docs104).

## radlib-go fix/review-lows (e3974d17)
Diff read whole. mp4: in streaming mode (size < 0) bareSamples resets per moof; samples are dropped each fragment so memory stays flat, and the test sends 4 fragments of 2^21 samples (over the 2^22 limit in total). xlsx ErrTooLarge text fixed with a test; epub, app/update godoc and kv message are wording only. PLAN.md and release notes lines present. No API change.
- Nit (no action): app/update/install.go comment line is now over-long after the edit (gofmt unaffected).
Gates (CGO_ENABLED=0 unless noted): `go build ./...` ok; `go vet ./media/mp4 ./doc/xlsx ./doc/epub ./app/update ./storage/kv` ok; `CGO_ENABLED=1 go test -race -count=1` same pkgs: all ok; `GOARCH=386 go test -short -count=1` same: ok; `go run ./internal/apicompat -only-breaks`: 0 failing, 56 compatible.

## radlib-go v2-review-lows (dc104d95)
- kv: new `ErrNeedsReopen`, wrapped (`%w: %w`, go 1.24 ok) by the failed-commit error that later writes and Begin(true) return. Additive, godoc'd, test covers both paths. OK.
- trash: when ctx ended during the portal call the error wraps ErrNoTrash and ctx.Err(), and says the item may or may not have moved. Package doc updated; test uses a blocked fake portal. `last` is non-nil on that path (loop always sets it). OK.
- ics duration: `P1W` with anything after it (`P1W2D`, `P1WT1H`, `P1WT`) rejected, matching RFC 5545 dur-week. Correct; `-P1W` and `P1W` still pass.
- ics leap second: second 60 is accepted and maps to the NEXT second (23:59:60 -> 00:00:00 next day), same as time.Date normalisation. Judgement: acceptable. Go cannot represent a leap second, the alternatives (reject, or clamp to :59) either refuse valid RFC input or silently move it backwards; one second forward matches what time.Date does and the doc comment says so. Nit: it also accepts `120060` (not at a day end), which RFC 5545 does not strictly allow; lenient and harmless, left as is. Test covers UTC, a zone, and 61 rejected.
Gates: build ok; vet `./storage/kv ./sys/trash ./encoding/ics` ok; race tests ok; 386 short ok; apicompat: 0 failing, 7 allowed (the known v2 breaks), 74 compatible.

## radlib-go v2-win32-coinit (6b0a872e)
Exports `CoInitializeEx(uint32) error`, `CoUninitialize()` and four COINIT_* constants in sys/win32 (windows only), and dialog_windows.go now uses them (the local procs were moved, not duplicated). Semantics checked: S_OK and S_FALSE (positive) give nil, failures return HRESULT (Failed() is h < 0); godoc names RPC_E_CHANGED_MODE and the thread-lock requirement. Constant values correct (0x0, 0x2, 0x4, 0x8). Behaviour of BrowseForFolder unchanged. Additive. Gap: no test (cannot run on this host); real-Windows behaviour is untested.
Gates run here (the author's disk-full gap):
- `GOOS=windows GOARCH={amd64,386,arm64} go vet ./sys/win32/ ./sys/...` clean for all three; `GOOS=windows GOARCH=<each> go build ./...` clean for all three.
- `GOOS=windows go test -c ./sys/win32` compiles; linux `go vet ./sys/win32` and `go build ./...` ok.
- `go run ./internal/apicompat -only-breaks`: 0 failing, 7 allowed, 79 compatible (5 more than v2 itself: the new symbols). Note apicompat covers windows/amd64 only, so 386 and arm64 are covered by vet/build alone.

## radui-go v2-review-lows (2cbf7ce)
Whole diff read. Palette: new `cmd(i)` accessor removes every unguarded `Commands[hits[i]]` (no panic if Commands is shortened without SetCommands); Close with no Root now resets the layer; Up/Down skip disabled commands (`step`, stays put if all disabled; with no selection Up lands on n-2, same as before). Title paragraph direction now Auto (zero value of bidi.Direction, verified in text/layout.go) for LTR. TabBar: a non-left release during a drag no longer drops. SpinBox: LC_NUMERIC used without a Root (resolveLocale takes env; DatePicker/Calendar pass LC_TIME), stale formatter cleared on locale change, apostrophe variants accepted as Swiss group separator. lineOf: offset before first line returns 0 (test updated). Tests added for each. 
- Nit: `sf.group != ""` in spinfmt.go is redundant after ContainsAny.
- Nit: charBox still indexes Lines[0] with empty Lines (pre-existing; callers appear to guard, not verified exhaustively).
Gates: `CGO_ENABLED=0 go build ./...`, `go vet ./widget ./a11y` ok; `CGO_ENABLED=1 go test -race -count=1 ./widget ./a11y`: ok (widget 388s, a11y 3.5s); `GOARCH=386 go test -short -count=1 ./widget ./a11y`: ok. No exported API change (resolveLocale is unexported), so apicompat not run.

## radui-go docs/104-uia-design (da6f1b1)
Checked against window/com_windows.go and window/win32_windows.go. Accurate: comInit calls CoInitializeEx with APARTMENTTHREADED|DISABLE_OLE1DDE; called from the backend constructor (win32_windows.go:170) on the locked UI thread (uithread.go:97); balanced by comUninit in backend close (:199-201); RPC_E_CHANGED_MODE returns false so no uninit; reason is #86 file dialogs. The claim that the UI thread is an STA "for the window's lifetime" is really the backend's lifetime (slightly loose, left). Table 12.3 item 1 struck and the 13.1 gate A0 bullet about host-provider pointers are consistent with the doc's own structure. One stale statement found: the 9.2 fallback paragraph still told the reader to call CoInitializeEx(STA) from the hook, which is now wrong. Fixed in 80e17e8 (pushed to docs/104-uia-design). Doc only; no gates apply.
- Open for the doc (not fixed): once radlib exports CoInitializeEx (v2-win32-coinit), window/com_windows.go's own declarations can go on v2; the doc's `comInit` references remain valid.
