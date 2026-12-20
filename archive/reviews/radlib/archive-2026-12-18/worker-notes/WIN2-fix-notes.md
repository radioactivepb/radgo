# Windows 2.0 smoke rerun fixes (W1, W7C) - 2026-12-17

Source: Josh's Windows 11 x86_64 rerun (admin, 150%) at radlib 53d92645 / radui e4286475.
Branches fix/windows-tests-2 (off origin/v2), pushed, not merged.
- radlib-go 8bf555e (ff6fd8e A, c005c83 B, 8bf555e G helper)
- radui-go d3b1d94 (f07d551 C, 890eaf8 D, 925bec1 E, d404bc4 F, d3b1d94 G)

A radlib testutil TestIsolateSession: test-only. Windows reports 0777 for folders;
  mode checked only off Windows (still checks IsDir). IsolateSession unchanged (the
  per-user temp folder ACL keeps it private).
B radlib fileop absolute_target: test-only, NOT a safety bug. CreateSymbolicLinkW
  cleans an absolute target lexically when the link is made; the substitute name
  (what Windows follows and what os.Readlink returns) is <d>\data\m, an absent item,
  so Move/Replace of that link is an ordinary replace. Matches the evidence: if
  Readlink had kept the "..", locate/EvalSymlinks would have reached data\b\m -> y and
  refused. Test now skips when the made link's target has no ".." left (message says so).
  Risk, not verified: Windows resolves ".." in RELATIVE link targets lexically too,
  whereas linkLeadsTo resolves per component (Unix). Relative case errs safe in the
  kit's test; a crafted relative target (..\q\..\b\y with q a linked folder) could
  differ the other way. Needs a real-Windows probe before deciding.
C radui ibus: test-only; expectations via filepath.FromSlash.
D radui testutil: test-only; mirrors radlib 81339e1 (PathUnescape bus path) + mode check.
E radui xkb/compose: test-only; 4 tests skip on Windows (quoted Windows paths are
  Compose escapes; os.UserHomeDir ignores HOME on Windows).
F radui widget TestDropFiles: test-only; fileURLPath was already right (C:\x for
  file:///C:/x, \Users\me for file:///Users/me). Test expects native paths and has a
  file:///C:/Users/me/b.txt case.
G W7C: the formatted text was wrong, not the font. qa2ui set Decimals=2 after
  NewSpinBox(…, 1234567.89, …) without SetValue; NewSpinBox rounds with Decimals 0, so
  every box showed 1234568.00 (ar-EG ١٬٢٣٤٬٥٦٨٫٠٠ = the ٠٠ Josh saw). Fixed the helper
  (SetValue after Decimals); radui test TestSpinBoxArabicDigitsQA2 checks code points
  (U+0668 U+0669 with SetValue, ٠٠ without); Decimals doc says to SetValue after it.
  No radlib product change; radui need not re-pin radlib (helper is its own module).
  Ask Josh at the next run: all five boxes should now end .89 / ٨٩.

Gates: gofmt clean; CGO_ENABLED=0 build; vet linux/amd64, windows amd64/arm64/386,
darwin/arm64 OK in both; go test -short on touched packages OK (Linux); apicompat
-old origin/v2: 0 failing in both. Windows tests not run (no Windows/Wine here).
