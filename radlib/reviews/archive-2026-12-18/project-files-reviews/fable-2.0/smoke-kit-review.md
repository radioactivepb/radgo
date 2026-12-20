# 2.0 smoke kit review (test/v2.0.0-smoke)

Checked: bash -n and PowerShell parse OK; .ps1 is ASCII, no ternary, ??, &&, -Parallel; item counts and IDs agree; .md text is read by both runners (awk and PowerShell versions give identical text); everything lives under radtest-2.0, Notes settings redirected.

Changed:
1. BLOCKER: both "How to run" blocks checked out origin/v2, which has no kit. Now origin/test/v2.0.0-smoke.
2. Runners printed their own hints in cyan (keychain, wallet, F5 parts A-E, W4 steps, part 2 header). Now plain; cyan is only the .md text.
3. Keychain "Always Allow" and KDE Wallet instructions were only in the runner; added to the .md How to run step 3.
4. Palette, TabBar and SpinBox "It's a FAIL if" said "anything looks different"; replaced with concrete lists.
5. F13 FAIL wording: plain words for the exec bit.
6. --help in run-smoke-2.0.sh cut off mid-sentence; fixed.

Not fixed: optional WC1/MC4 (Notepad session state, TextEdit container files) can write outside radtest-2.0; no switch to move them. qa2ui/widgets config writes unchecked. Go telemetry (already stated in the .md).
