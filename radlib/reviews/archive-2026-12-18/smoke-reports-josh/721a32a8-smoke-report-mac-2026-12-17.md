# v2.0.0 smoke test report (mac, arm64)

- Run started: 2026-12-17 22:32:27 (finished 2026-12-17 22:33:38)
- Mode: full, only M1,M2,MZ
- Go: go version go1.26.12 darwin/arm64 (GOTOOLCHAIN=go1.26.12)
- radlib-go commit: 77a383d6 (expected 77a383d6)
- radui-go commit: aad9a8a6 (expected aad9a8a6)
- Machine:
```
  ProductName:		macOS
  ProductVersion:		27.3
  BuildVersion:		26C62
  chip: Apple M5 (Apple silicon: 1)
  arch: arm64
```

| ID | Title | Kind | Result | Notes | Log file |
|---|---|---|---|---|---|
| M1 | Short tests, both repos | AUTO | PASS | no FAIL/panic lines in either repo | logs/M1.log |
| M2 | sys/pty on macOS | AUTO | PASS | all six tests PASS, no SKIP | logs/M2.log |
| MZ | Nothing left behind | AUTO | FAIL | radlib-go is not clean: ?? .DS_Store ; no test items left in the keyring | logs/MZ.log |

Automatic items: M1 M2 M6 M6B MC1 MC2 MZ. Eyes/hands items: M3 M4 M5 M7 M8 M9 M10 M11 M12 M13 MC3 MC4 MC5 MC6. Optional: M4 M6B M12 M13 MC1 MC2 MC3 MC4 MC5 MC6.

## FAIL: MZ Nothing left behind

Notes: radlib-go is not clean: ?? .DS_Store ; no test items left in the keyring

Last 40 lines of logs/MZ.log:
```
git status in /Users/tester/Downloads/radtest-2.0/radlib-go: ?? .DS_Store
git status in /Users/tester/Downloads/radtest-2.0/radui-go: clean
$ (cd /Users/tester/Downloads/radtest-2.0 && /Users/tester/Downloads/radtest-2.0/bin/qa2sys keyring-leftovers)   [limit 120s]
RESULT PASS no test items among 144 keyring items
[exit 0]
```
