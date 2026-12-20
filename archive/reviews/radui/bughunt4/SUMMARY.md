# Bug hunt 4: radui-go summary (main 812973c, 2026-12-15 CT)


Gates on main: `CGO_ENABLED=0 go build ./...` clean, `go vet ./...` clean, `CGO_ENABLED=1 go test -race -short ./...` all packages pass.
7 new confirmed bugs, filed as radui-go issues #172-#178 on milestone v1.2.1 (titles start "B4"). 1 High, 1 Medium, 5 Low; 3 carry the security label. None needs Josh's machines.
The supervisor re-ran every repro test in a clean worktree and saw each one fail on main (WIN-1 confirmed by code reading only).

| Issue | ID | Sev | Labels | Title |
|---|---|---|---|---|
| #172 | WTEXT-1 | High | bug, security | CodeEditor repaint of a long line with wavy (spell-check) marks takes seconds (1.8 s at 12 KB, 6.8 s at 48 KB) |
| #175 | PROTO-6 | Medium | bug, security | xkb: package-global vmodOrder; one keymap with 24 virtual modifiers corrupts later keymaps; concurrent Parse races |
| #173 | WTEXT-2 | Low | bug | CodeEditor lays out lines with lone CR/U+2028/U+2029/U+0085 as two lines |
| #174 | WTEXT-3 | Low | bug | CodeEditor long-line chunk cache grows without bound with edits and no paint |
| #176 | PROTO-7 | Low | bug, security | 32-bit: huge IME DeleteAfter overflows and panics TextField/TextArea/CodeEditor |
| #177 | WCORE-1 | Low | bug | a11y SetValue NaN stored in SplitView.Ratio and ColorPicker HSV |
| #178 | WIN-1 | Low | bug | Windows: global `creating` handler shared across Apps' UI threads (hunt-3 suspect WIN-9, now confirmed) |

Hunt-3 fixes: all 32 closed fixes hold (#137-#156, #158-#167, #169, #170). #145's leftover slowness is now explained by #172.
Still open from hunt 3: #157 is half fixed (delete_id of a live client object still frees it; comment added on #157). #168 unchanged.

Area reports: wcore.md, wtext.md, proto.md, win.md, tga.md. Repro tests: repro-tests/ (mirrors package paths).
Models: Opus 5.5 for wtext, proto, win; Sonnet 5.5 for wcore, tga.
