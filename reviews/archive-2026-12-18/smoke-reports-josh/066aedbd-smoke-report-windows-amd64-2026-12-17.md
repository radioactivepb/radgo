# v2.0.0 smoke test report (windows amd64)

- Run started: 2026-12-17 11:49:50 (finished 2026-12-17 12:10:36)
- Mode: full
- Go: go version go1.26.12 windows/amd64 (GOTOOLCHAIN=go1.26.12)
- radlib-go commit: 53d92645 (expected 53d92645)
- radui-go commit: e4286475 (expected e4286475)
- Machine:
```
  Microsoft Windows 11 Pro 10.0.26300 build 26300
  arch: amd64 (OS); PowerShell process AMD64; Go host amd64
  PowerShell: 5.1.26100.10248
  display scale: 150%
```

| ID | Title | Kind | Result | Notes | Log file |
|---|---|---|---|---|---|
| W1 | Short tests, both repos | AUTO | FAIL | radlib-go: exit 1, 8 FAIL/panic line(s). radui-go: exit 1, 28 FAIL/panic line(s). | logs\W1.log |
| W2 | sys/trash and the Recycle Bin | AUTO | PASS | 3 items in the bin with their original paths, in 1 s, no dialog; restored and cleaned; radtest-file.txt restored | logs\W2.log |
| W5 | sys/win32 and sys/serial tests, also 32-bit | AUTO | PASS | sys/win32 ok (TestCallPointerSurvivesStackGrowth PASS); 386 sys/win32 and sys/serial ok | logs\W5.log |
| W6 | notify, tray and keyring say not available, no hang | AUTO | PASS | notify: not available, cleanly; tray: not available, cleanly; keyring: not available, cleanly | logs\W6.log |
| W9 | #85 32-bit window tests; #185 archives keep the exec bit | AUTO | PASS | 386 window tests ok, no 0xc0000409; archive keeps -rwxr-xr-x on notes; copy C:\Users\Anna\Downloads\radtest-2.0\notes-0.0.1-linux-amd64.tar.gz to the Fedora machine for F13 | logs\W9.log |
| W4 | folder picker and COM | HANDS | PASS | you: PASS; auto: pick: ok; cancel: ok; pick again: ok | logs\W4.log |
| W7 | #118 CommandPalette | HANDS | PASS | you: PASS | logs\app-qa2ui.log |
| W7B | #117 TabBar drag reorder | HANDS | PASS | you: PASS | logs\app-qa2ui.log |
| W7C | #123 SpinBox locale | HANDS | PASS | you: PASS (not sure if this is what we are testing but the last two digits of the arabic number (the one that is supposed to look like an upside-down V and a 9, which im guessing is 8 and 9) show up instead as two centered dots ٠٠) | logs\app-qa2ui.log |
| W8 | #121 dialog buttons and focus | HANDS | PASS | you: PASS | logs\app-widgets.log |
| W10 | 32-bit compress tests (optional) | AUTO | NOT RUN | optional; -WithOptional runs it |  |
| W3 | sys/trash on a USB stick (optional) | HANDS | NOT RUN | optional; -WithOptional runs it |  |
| WC1 | #28 copy and paste with Notepad (optional) | HANDS | NOT RUN | optional; -WithOptional runs it |  |
| WC2 | #28 Japanese input in the code editor (optional) | HANDS | NOT RUN | optional; -WithOptional runs it |  |
| WC3 | #29 #108 superscripts and inline pictures at 150% (optional) | HANDS | NOT RUN | optional; -WithOptional runs it |  |
| WZ | Nothing left behind | AUTO | PASS | checkouts clean, test folders gone, Recycle Bin clean | logs\WZ.log |

Automatic items: W1 W2 W5 W6 W9 W10 WZ. Hands items: W3 W4 W7 W7B W7C W8 WC1 WC2 WC3. Optional: W3 W10 WC1 WC2 WC3.

## FAIL: W1 Short tests, both repos

Notes: radlib-go: exit 1, 8 FAIL/panic line(s). radui-go: exit 1, 28 FAIL/panic line(s).

Last 40 lines of logs\W1.log:
```
?   	git.radon.win/radon/radui-go/v2/internal/testfont	[no test files]
?   	git.radon.win/radon/radui-go/v2/internal/testfont/testtheme	[no test files]
--- FAIL: TestIsolateSession (0.01s)
    session_test.go:48: runtime dir: &{radui-rt1319571521 16 {2169635710 31297103} {2169635710 31297103} {2169635710 31297103} 0 0 0 0 {{} {0 0}} C:\Users\Anna\AppData\Local\Temp\radui-rt1319571521 0 0 0 false} <nil>
    session_test.go:52: DBUS_SESSION_BUS_ADDRESS = "unix:path=C%3a\\Users\\Anna\\AppData\\Local\\Temp\\radui-rt1319571521\\no-bus", not in the test's runtime directory
    session_test.go:52: DBUS_SYSTEM_BUS_ADDRESS = "unix:path=C%3a\\Users\\Anna\\AppData\\Local\\Temp\\radui-rt1319571521\\no-bus", not in the test's runtime directory
--- FAIL: TestIsolateSessionE2EKeepsDisplay (0.00s)
    session_test.go:363: session bus "unix:path=C%3a\\Users\\Anna\\AppData\\Local\\Temp\\radui-rt1382677161\\no-bus", not in the test's runtime directory
FAIL
FAIL	git.radon.win/radon/radui-go/v2/internal/testutil	1.554s
ok  	git.radon.win/radon/radui-go/v2/internal/x11	4.623s
?   	git.radon.win/radon/radui-go/v2/internal/x11/x11test	[no test files]
ok  	git.radon.win/radon/radui-go/v2/platform/darwin	0.810s
?   	git.radon.win/radon/radui-go/v2/platform/wayland	[no test files]
?   	git.radon.win/radon/radui-go/v2/platform/wayland/staging	[no test files]
ok  	git.radon.win/radon/radui-go/v2/platform/wayland/xkb	1.112s
--- FAIL: TestIncludeAndOverride (0.02s)
    compose_test.go:82: include: ""
--- FAIL: TestExpand (0.00s)
    more_test.go:21: expand("%H/.XCompose") = "C:\\Users\\Anna/.XCompose", want "/home/x/.XCompose"
--- FAIL: TestIncludes (0.03s)
    more_test.go:53: included entry: ""
--- FAIL: TestLoadCandidates (0.01s)
    more_test.go:82: compose: no system Compose table for the locale
FAIL
FAIL	git.radon.win/radon/radui-go/v2/platform/wayland/xkb/compose	1.143s
ok  	git.radon.win/radon/radui-go/v2/text	9.405s
--- FAIL: TestDropFiles (0.00s)
    dnd_test.go:56: after drop "\\Users\\me\\My Notes.txt \\tmp\\a.png https://example.com/x", want "/Users/me/My Notes.txt /tmp/a.png https://example.com/x"
    dnd_test.go:59: text area form "\\Users\\me\\My Notes.txt\n\\tmp\\a.png\nhttps://example.com/x"
FAIL
FAIL	git.radon.win/radon/radui-go/v2/widget	66.927s
ok  	git.radon.win/radon/radui-go/v2/widget/icon	0.945s
?   	git.radon.win/radon/radui-go/v2/widget/internal/icons	[no test files]
ok  	git.radon.win/radon/radui-go/v2/widget/pdfexport	0.421s
ok  	git.radon.win/radon/radui-go/v2/widget/spellcheck	1.095s
ok  	git.radon.win/radon/radui-go/v2/widget/syntax	0.506s
ok  	git.radon.win/radon/radui-go/v2/window	1.177s
FAIL
[exit 1]
```
