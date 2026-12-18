# v2.0.0 smoke test report (mac, arm64)

- Run started: 2026-12-17 21:50:01 (finished 2026-12-17 22:00:58)
- Mode: manual-only
- Go: go version go1.26.12 darwin/arm64 (GOTOOLCHAIN=go1.26.12)
- radlib-go commit: 8bf555ec (expected 8bf555ec)
- radui-go commit: d3b1d94c (expected d3b1d94c)
- Machine:
```
  ProductName:		macOS
  ProductVersion:		27.3
  BuildVersion:		26C62
  chip: Apple M5 (Apple silicon: 1)
  arch: arm64
  display scale: 200%
```

| ID | Title | Kind | Result | Notes | Log file |
|---|---|---|---|---|---|
| M3 | sys/trash in the Finder's Trash | HANDS | PASS | you: PASS; auto: radtest-file.txt is back after Put Back | logs/M3.log |
| M5 | sys/notify banner | EYES | PASS | you: PASS; auto: notify: sent with no error (backend macos); notify: sent with no error (backend macos) | logs/M5.log |
| M7 | Notes app with the new tray and notify calls (menu bar) | HANDS | PASS | you: PASS; auto: Notes ended; notes folder held: Untitled.md Welcome.md  | logs/app-notes.log |
| M8 | #118 CommandPalette | HANDS | PASS | you: PASS | logs/app-qa2ui.log |
| M9 | #117 TabBar drag reorder | HANDS | PASS | you: PASS | logs/app-qa2ui.log |
| M10 | #123 SpinBox locale | HANDS | PASS | you: PASS | logs/app-qa2ui.log |
| M11 | #121 dialog buttons and focus | HANDS | PASS | you: PASS | logs/app-widgets.log |
| M4 | sys/trash on a USB stick (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| M12 | VoiceOver on the palette (optional, report only) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| M13 | VoiceOver gallery checklist (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| MC3 | native menu shortcut and VoiceOver (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| MC4 | #28 copy and paste with another app (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| MC5 | #28 Japanese input in the code editor (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |
| MC6 | #29 #108 superscripts and inline pictures at a larger scale (optional) | HANDS | NOT RUN | optional; --with-optional runs it |  |

Automatic items: M1 M2 M6 M6B MC1 MC2 MZ. Eyes/hands items: M3 M4 M5 M7 M8 M9 M10 M11 M12 M13 MC3 MC4 MC5 MC6. Optional: M4 M6B M12 M13 MC1 MC2 MC3 MC4 MC5 MC6.
Automatic items were NOT run (--manual-only).
