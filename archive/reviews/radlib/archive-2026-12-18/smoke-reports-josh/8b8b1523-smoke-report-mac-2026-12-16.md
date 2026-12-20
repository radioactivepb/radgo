# v1.3.0 smoke test report (mac)

- Run started: 2026-12-16 17:53:35 (finished 2026-12-16 18:10:10)
- Mode: manual-only
- Go: go version go1.26.12 darwin/arm64 (GOTOOLCHAIN=go1.26.12)
- radlib-go commit: 0215e9f6 (expected 0215e9f6)
- radui-go commit: 353b755b (expected 353b755b)
- Machine:
```
  ProductName:		macOS
  ProductVersion:		27.3
  BuildVersion:		26C62
  arch: arm64
  display scale: 200%
```

| ID | Title | Kind | Result | Notes | Log file |
|---|---|---|---|---|---|
| M9 | #61 password box and input source (was M5, failed Dec 14) | HANDS | PASS |  | logs/app-widgets.log |
| M10 | #61 Cmd-W in the password box (was M6) | HANDS | PASS |  | logs/app-widgets.log |
| M11 | #81 emoji picker and the password box (was M7) | HANDS | PASS | 5 emojis [1 'dropped' log line(s)] [dropped lines: radui ime: dropped 1 calls: no text field has the keyboard in that window/] | logs/app-widgets_dbg.log |
| M12 | #166 Notes rename Shopping in the app | HANDS | PASS |  [auto: folder holds only Shopping.md with its text] | logs/app-notes_rename.log |
| M13 | #115 typing in a 10 MB file and a 5 MB line | HANDS | PASS | part1: ; part2:  | logs/app-widgets.log |
| M14 | #94 menus in the top bar (quick look) | HANDS | PASS |  | logs/app-widgets.log |
| M15 | #109 Notes icon in the top bar | HANDS | PASS |  | logs/app-notes.log |
| MG2 | G2 right-to-left controls (#228 wording) | HANDS | PASS |  | logs/app-widgets_rtl.log |
| MG3 | G3 wrapping next to Arabic and Hebrew (#228 wording) | HANDS | PASS |  | logs/app-widgets_rtl.log |

Automatic items: M1 M2 M3 M4 M5 M6 M7 M8. Eyes/hands items: M9 M10 M11 M12 M13 M14 M15 MG2 MG3.
Automatic items were NOT run (--manual-only).
