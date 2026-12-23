# Desktop testing on real machines

This is the hand test Josh runs on a real Mac, a real Windows PC and Linux. It uses
`examples/desktop-smoke`, a small app with one tab per area and an event log at the
bottom. Each OS takes about 20 minutes. Write down the number of every check that does
not match its "Expected" and report it as described at the end.

The app prints every log line to the terminal too, so keep the terminal open. The
**Copy log** button copies the whole log to the clipboard.

"Primary" means Command (⌘) on macOS and Ctrl on Windows and Linux.

## 1. Build (on the Fedora machine)

From the radui-go checkout:

```sh
cd ~/src/radui-go                  # wherever the checkout is
git fetch origin
git checkout main
git pull
export GOPRIVATE=git.radon.win CGO_ENABLED=0
export GOTOOLCHAIN=go1.26.12      # makes sure Go 1.26.12 is used, even if the packaged Go is older or pinned to local
mkdir -p ~/radui-smoke

GOOS=darwin  GOARCH=arm64 go build -o ~/radui-smoke/desktop-smoke-mac     ./examples/desktop-smoke
GOOS=windows GOARCH=amd64 go build -o ~/radui-smoke/desktop-smoke.exe     ./examples/desktop-smoke
GOOS=linux   GOARCH=amd64 go build -o ~/radui-smoke/desktop-smoke-linux   ./examples/desktop-smoke

# For the VoiceOver checks (issues #19, #21) and the Mac a11y tests (#7, #9):
GOOS=darwin GOARCH=arm64 go build  -o ~/radui-smoke/widgets-mac       ./examples/widgets
GOOS=darwin GOARCH=arm64 go test -c -o ~/radui-smoke/a11y-mac.test    ./a11y
# For the Mac password field checks (issue #61):
GOOS=darwin GOARCH=arm64 go test -c -o ~/radui-smoke/window-mac.test  ./window
```

For a Windows on ARM PC, use `GOARCH=arm64` and name it `desktop-smoke-arm64.exe`. For an
Intel Mac, use `GOARCH=amd64`.

With `GOTOOLCHAIN=go1.26.12` set, `go` downloads that toolchain the first time it runs.
If `go build` cannot fetch `git.radon.win/radon/radlib-go`, check that git can reach
git.radon.win (`git ls-remote https://git.radon.win/radon/radlib-go.git main`).

## 2. Copy to the other machine

Any way works: a USB stick, a shared folder, or `scp` if the other machine accepts SSH:

```sh
scp ~/radui-smoke/*-mac ~/radui-smoke/a11y-mac.test you@the-mac.local:~/
scp ~/radui-smoke/desktop-smoke.exe you@the-pc:Desktop/   # needs OpenSSH Server on Windows
```

**macOS.** Files copied with a browser, AirDrop or some USB tools get the quarantine
flag, and Gatekeeper then refuses to open them. In Terminal on the Mac:

```sh
cd ~
chmod +x desktop-smoke-mac widgets-mac a11y-mac.test
xattr -d com.apple.quarantine desktop-smoke-mac widgets-mac a11y-mac.test   # "No such xattr" is fine
```

If macOS still says it "cannot be opened because Apple cannot check it": System Settings >
Privacy & Security, scroll down, **Open Anyway**. If the shell prints `killed: 9`, re-sign
it: `codesign -s - -f desktop-smoke-mac`.

**Windows.** SmartScreen blocks unsigned programs the first time: on "Windows protected
your PC" click **More info**, then **Run anyway**. (Or right-click the file >
Properties > tick **Unblock** > OK, before starting it.)

## 3. Start it

Start it from a terminal so the log is saved too:

| OS | Command |
|---|---|
| macOS | `~/desktop-smoke-mac 2>&1 \| tee ~/smoke-mac.log` |
| Windows (PowerShell) | `cd $HOME\Desktop; .\desktop-smoke.exe 2>&1 \| Tee-Object smoke-windows.log` |
| Linux | `~/radui-smoke/desktop-smoke-linux 2>&1 \| tee ~/smoke-linux.log` |

Add `-auto` to also run the automatic checks; they log `auto PASS` or `auto FAIL` lines
(the maximize check says `SKIP` on tiling desktops, which refuse maximize).
`-dark` starts in the dark theme.

## 4. Checks on every OS

Do these on each OS. The per-OS sections after this list what is different and what to
add.

**Tab 1 Window**

1. The window opens titled "radui desktop smoke", at about 900 × 640, with the log
   showing `start:`, `size:`, `scale:`, `state:` and `appearance:` lines.
   Expected: no error in the terminal.
2. Type a new title with accents and CJK (for example `smoke ✓ é 日本`) and click
   **Set title**. Expected: the title bar (and the Dock/taskbar entry) shows it exactly.
3. Resize from each edge and corner. Expected: content follows smoothly, no black or
   garbage strips, `size:` lines in the log, and it will not go smaller than 520 × 400.
4. **Maximize / restore**, then the title bar's own maximize button, then double-click
   the title bar. Expected: the `State` row says `maximized`, then `normal` again.
5. **Full screen / leave** (the button or menu; F11 also works on Windows and Linux, but on
   a Mac F11 is Show Desktop unless you press Fn+F11), then leave it the same way. Expected: fills the screen, then comes
   back to the same size and place.
6. **Minimize**, then bring it back from the Dock/taskbar. Expected: it comes back
   drawn, not blank.
7. Click another app, then back. Expected: `Focus` row goes `false` then `true`.

**Tab 2 Keys & text** (issue #20 for the HiDPI and keyboard part)

8. Click outside any text field (on a heading), then press Primary+S, Primary+O
   (cancel the dialog), Primary+Shift+S (cancel), Primary+Shift+Z, Primary+F,
   Primary+Plus (the = key with Primary, with and without Shift), Alt+1.
   Expected: one `shortcut/menu:` line per press, with the right name, except Primary+O
   and Primary+Shift+S: they log `file dialog (open files) shown` and
   `file dialog (save) shown` (Open lets you pick several files), then `cancelled`.
   The dialog should appear within about a second (issue #90). If it is slow on
   Linux, run the app again with `RADUI_PORTAL_DEBUG=1` in the environment and
   note the times it prints (`parent ... after`, `request sent after`,
   `answered after`); then try once more with `RADUI_PORTAL_NOPARENT=1` as well,
   which leaves the parent window out of the request, and say whether the
   dialog is still slow.
9. Open each menu (File, Edit, Window) with the mouse. Expected: shortcuts shown in the
   platform's form: `⌘S`, `⇧⌘S` on macOS; `Ctrl+S`, `Ctrl+Shift+S` elsewhere.
10. File > Recent > **second.txt** (click the submenu item). Expected: log
    `submenu click: second.txt` (issue #19).
11. Click the **Key tester** box, press a few letters, arrows, F5, Home, and hold a key
    down. Expected: `key tester:` lines with the right key names and modifiers;
    `(repeat)` while held; Esc and Tab leave the box.
12. In **Text field** type `héllo wörld`, then a dead-key accent if your layout has one
    (Option-e e on macOS; AltGr or a dead-key layout elsewhere). Expected: the text
    appears as typed; the log shows each change.
13. Turn on an input method (macOS: Japanese Romaji or Pinyin; Windows: Microsoft IME
    Japanese; Linux: IBus or Fcitx with Japanese/Pinyin). Clear the field first (Primary+A, Delete). Type `nihon`, then
    Space to convert, Enter to commit. Expected: the uncommitted text shows underlined in
    the field, the candidate window sits next to the caret (not at a screen corner),
    and after Enter the field holds `日本` and the log says `(2 characters)`.
14. In the **Text area** type two lines, press Tab (inserts a tab), then Esc and Tab
    (focus moves on). Shift+Tab goes back.
15. Press Tab repeatedly from the top. Expected: focus moves through every control in
    order, with a visible focus ring, and skips nothing that can be used.

**Tab 3 Clipboard & menus**

16. **Copy to clipboard**, then paste into another app (a text editor). Expected:
    `radui clipboard ✓ 🙂 <os>` exactly, emoji included.
17. Copy some text in the other app (with an accent or emoji), then **Read clipboard**.
    Expected: the log shows it exactly. Also paste it into the Source field with Primary+V.
18. Click **Long menu below this button**. Expected: a 30-item menu. Where native popups
    exist (macOS, Linux Wayland and X11) it may extend past the window's edge. Make the
    window small, move it near the bottom of the screen and open it again: the menu must
    flip or slide to stay on the screen. If the menu is taller than the screen it must
    scroll (mouse wheel, or hover at its top and bottom edge) so that the last item can
    be reached.
19. Open the **Dropdown**, pick Option 20 with the mouse, then with the keyboard
    (focus it, Alt+Down or Space, arrows, Enter). Expected: `dropdown: Option 20` each time.
20. Right-click on an empty part of a page, and again near the bottom-right corner of the
    window. Expected: a context menu with "Context menu: first", "Context menu: second"
    and a "More" submenu; choosing an item logs it. The app must not quit (on Wayland it
    once died with `broken pipe` in the terminal).
21. Open a menu and click outside the app. Expected: the menu closes, the click is not
    lost or sent twice.

**Tab 4 Files & drop**

22. **Open file…**, pick a file. Expected: the system's file dialog, on top of this
    window, with the filters "Text" and "All files"; the log shows the full path.
23. Open again and press Cancel. Expected: `cancelled`.
24. **Open files…** (pick 2), **Open folder…**, **Save as…** (suggested name
    `smoke-test.txt`). Expected: each logs the path(s); Save as does not create the file.
25. Drag a file from the file manager (Finder/Explorer/Files/Dolphin) onto the drop
    zone, then drag some selected text from a browser or editor. Expected: the zone
    highlights while the drag is over it, and the log shows `dropped text/uri-list`
    with a `file://` URI, then `dropped text/plain...` with the text.

**Tab 5 Look & a11y**

26. Switch the desktop between light and dark mode (and change the accent colour if the
    desktop has one) while the app runs. Expected: the app follows within a second;
    `appearance:` and `theme changed:` lines in the log; "Desktop says" matches.
27. **Dark**, **Light**, then **Follow desktop**. Expected: the app switches by hand,
    and Follow desktop at once goes back to what the desktop says (light or dark and
    its accent; a `theme changed:` line when that differs), then keeps following
    desktop changes (issue #83).
28. **Show a toast**. Expected: a toast appears and goes away by itself.
29. Scroll down to Documents, then close document tabs with their × and with Primary+W. When none is left, Primary+W
    once more. Expected: each close is logged, and the last Primary+W closes the window
    (issue #19, "Cmd+W on the last tab").
30. Start the app again and quit with Primary+Q, and once more closing with the title
    bar's close button. Expected: the terminal ends with `desktop-smoke: closed cleanly`.

**HiDPI** (issue #20)

31. At every scale you can set (100%, 125%, 150%, 200%): text and lines are sharp,
    not blurry or doubled; the `scale:` line in the log matches the system setting;
    device pixels = logical × scale (rounded); there is no 1-pixel gap or cut-off at the
    right or bottom edge of the window, menus or scroll areas.
32. Scroll the event log with a mouse wheel and a touchpad. Expected: smooth scrolling
    that stops, and no smeared rows after scrolling.

## 5. macOS (Apple Silicon)

Run all of section 4 with `~/desktop-smoke-mac`, then:

33. The app's File, Edit and Window menus are inside the window. The menu bar at the
    top of the screen has only the standard menus (app menu with Hide and Quit, Edit with
    Emoji & Symbols, Window with Minimize, Zoom and Close); that is expected for now.
    Check that Hide, Minimize, Zoom and Close there work, that Command-Q quits, and that
    Edit > Emoji & Symbols inserts an emoji into the text field.
34. Check 13 with the Japanese input method: the candidate window must sit at the caret,
    and Command-Shift-Space/Globe key switching works while the field has focus.
35. Display scale: System Settings > Displays, pick "Larger Text" and "More Space".
    Then, if you have an external non-Retina monitor, drag the window to it.
    Expected: `scale:` goes 2 → 1 and the text stays sharp on both (issue #20).
36. **VoiceOver, short run** (issues #21, #19). Start `~/widgets-mac`, Command-F5 to
    turn VoiceOver on. Then from `a11y/VOICEOVER_CHECKLIST.md` do steps 5, 10–13
    (menus), 18 (toast announced: #21), and on the Data tab the spin button "Copies":
    VoiceOver must read its value, and say the new value after VO-Up/Down (#21).
    If you have time, the whole checklist is 85 steps.
37. **VoiceOver on the smoke app.** Start `~/desktop-smoke-mac`, VoiceOver on, Tab
    through tab 5. Expected: "Copies, 3, stepper" (or similar), "A checkbox, unchecked,
    checkbox", "An expander, collapsed, disclosure triangle"; VO-Space on the expander
    opens it and VoiceOver says "expanded" (issue #9). Show a toast: it is announced.
38. **Mac a11y tests** (issues #7 and #9). In Terminal:
    `RADUI_E2E=1 ~/a11y-mac.test -test.run 'TestTwoAdaptersFocus|TestTreeRowDisclose|TestNSAccessibility' -test.v`
    Windows flash open and closed. Expected: `PASS` for each. Paste the output.
39. `sw_vers` and the Mac model (Apple menu > About This Mac) go in the report.

**Password fields** (issue #61). A password field keeps the input method out, as a
native NSSecureTextField does: no composition, only Roman (ABC/U.S.-style) input
sources while it has focus, and secure keyboard entry (other apps can't read the keys)
only while it has focus and the app is in front. Add Japanese (Romaji) or Pinyin -
Simplified in System Settings > Keyboard > Input Sources, also Korean 2-Set and Russian
for checks 85 and 86, and show the input menu in the menu bar. Use `~/widgets-mac`
(its Password field is on the first tab). "The ioreg check" means running
`ioreg -l -w 0 | grep -i SecureInput` in Terminal and reading `kCGSSessionSecureInputPID`;
get the app's PID with `pgrep widgets-mac`.

77. In Terminal: `RADUI_E2E=1 ~/window-mac.test -test.run 'TestCocoa(Password|IME)E2E' -test.v`.
    Keep Terminal in front of other apps while it runs. Expected: `PASS` for both, with no
    "window did not become key" skip.
78. Start `~/widgets-mac`, switch to Japanese or Pinyin, click a normal text field and
    type `nihon` (or `nihao`). Expected: an underlined composition and a candidate window;
    Return commits it.
79. Click the Password field and type `nihon`. Expected: five dots, no underline, no
    candidate window. The input menu switches to a Roman source (ABC/U.S.).
80. Still in the Password field: in Terminal run `sleep 6; ioreg -l -w 0 | grep -i SecureInput`,
    and within the 6 seconds click back into the widgets app's Password field. Expected,
    when it prints: `kCGSSessionSecureInputPID` is the widgets app's PID. Type a key: it
    still types.
81. Command-Tab to another app and type there, then do the ioreg check. Expected: no PID
    for the widgets app, and Terminal's Secure Keyboard Entry warning doesn't name it.
82. Command-Tab back. Expected: the Password field has focus and secure input is on again
    (check 80's sleep trick). Click a normal field: secure input goes off, the input menu
    goes back to Japanese or Pinyin, and `nihon` composes again.
83. Start composing `nihon` in a normal field (candidate window open), then press Tab or
    click into the Password field. Expected: the composition is committed into the
    normal field as it was shown (the underlined text stays there, no longer underlined),
    the candidate window closes, and the Password field stays empty (no dots).
84. Optional: in the Password field press Option-E then E. Expected: `é` is typed (one
    dot), as in a native password field on a Roman layout.
85. Check 83 with Korean 2-Set: type `gks` in a normal field (한 underlined), then click
    the Password field. Expected: 한 is committed into the normal field and the
    Password field stays empty (no dots).
86. Switch to the Russian layout and click the Password field. Expected (by decision, as
    NSSecureTextField and Firefox do): the input menu switches to ABC and Russian can't be
    chosen while the field has focus, so non-Latin layouts can't type passwords there.
    Note whether a native password field (the unlock prompt in System Settings) does the
    same.
87. Focus the Password field, press Command-O (the Open dialog), Command-Tab to Terminal
    and do the ioreg check. Expected: no PID for the widgets app. Cancel the dialog and
    click the Password field: secure input comes back (check 80's sleep trick).
88. Focus the Password field, press Command-H, do the ioreg check. Expected: no PID for
    the widgets app.
89. With the Password field focused, close the window (Command-W or the red button), do
    the ioreg check: no PID for the app. Start it again, focus the Password field, press
    Command-Q, and check again.

103. (Numbered after check 102.) In the Password field, open Edit > Emoji & Symbols (or
    press Control-Command-Space) and pick an emoji. Expected: nothing is typed. The emoji
    picker is an input source too, and the password field allows only Roman ones, as
    native password fields do. In a normal field the same steps type the emoji.

If anything looks wrong, run it again with `RADUI_COCOA_DEBUG=1` and send the log.
The log holds the text typed into ordinary fields (through the keyboard, input methods,
the Character Viewer and dictation); text in password fields is shown only as a length.
A `dropped N calls` line means text arrived while no text field had the keyboard.
Type test text only while it runs, and read the log before you send it.

## 6. Windows 10 and 11

Run all of section 4 with `desktop-smoke.exe` (issue #18). These are known gaps on
Windows; check them, note what you see, but they already have issues:

- Menus, dropdowns and tooltips are drawn inside the window and are cut off at its edge
  (#49; the branch is in the optional section 7). Check 18's "past the window edge" does
  not apply.
- On 0.2.x drag and drop does not work yet (#52): check 25 is expected to do nothing.
  On 0.3 it works and carries HTML, images and RTF too (#52, radgo #36); the 0.3
  smoke kit has its checks.
- Narrator and other screen readers: the UI Automation provider (#51) is in 0.3
  (branch `v0.3`), with native popups served from their own windows (radgo #36). Its
  checks are `radui/a11y/NARRATOR_CHECKLIST.md`
  and the 0.3 smoke kit. On 0.2.x, skip screen-reader checks.
- The IME candidate window may not sit at the caret (#50; the branch is in section 7):
  note where it appears.

Windows-only checks:

40. Settings > System > Display > Scale: 125%, then 150% (sign out only if Windows asks).
    Restart the app at each. Expected: `scale: 1.25` / `1.5`; sharp text; title bar and
    borders the normal Windows size.
41. Change the scale while the app runs. Expected: a `scale:` line and the window
    re-lays out without restarting.
42. Second monitor, if you have one, at a different scale (for example laptop 150%,
    monitor 100%): drag the window across. Expected: `scale:` changes when the window
    is mostly on the other screen, the window keeps about the same physical size, text
    stays sharp. Maximize it on each monitor.
43. Settings > Personalization > Colors: switch Light/Dark and the accent colour.
    Expected: the app and its title bar follow (check 26).
44. Alt+F4 closes the app (`close requested` in the log, then `closed cleanly`).
45. Windows 10 and 11 both if you have them; note `winver` in the report.

Live resize and move (issue #48). The window used to freeze while you dragged it. It
should now redraw all the time:

46. Drag each edge and each corner slowly, then fast. Expected: the content follows the
    edge while the mouse button is still down, with no frozen picture and no flicker; the
    `size:` lines in the log appear during the drag, not only at the end.
47. Drag the title bar around the screen and across the edge to snap it. Expected: the
    window keeps drawing (the Window tab's clock and the log keep moving) while you hold
    it; no freeze, no black window.
48. Start a drag of an edge or the title bar and press Esc before letting go. Expected:
    the window goes back to where it was, still drawn, and the app keeps working.
49. Grow the window very fast with a corner (flick it to a much larger size). Expected:
    the new area shows the window's background colour until the next frame arrives, never
    black.
50. With two monitors at different scales, drag the window across by the title bar and
    by an edge, in both directions. Expected: no freeze, no black flash, `scale:` changes
    as in check 42, text stays sharp. Also open **Open file…** (check 22), cancel it, then
    resize the window: it must still redraw.

## 7. Pre-merge Windows branches (optional)

Native popups (#49) and the Windows IME (#50) are not on `main` yet. The branch
`desk/win-ime` contains both (it includes the popups work). If you have time on the
Windows PC, build it as well and run these extra checks. Nothing here has run on real
Windows yet, so every result is new information.

```sh
cd ~/src/radui-go
git fetch
git checkout desk/win-ime
export GOPRIVATE=git.radon.win CGO_ENABLED=0 GOTOOLCHAIN=go1.26.12
GOOS=windows GOARCH=amd64 go build -o ~/radui-smoke/widgets-winime.exe ./examples/widgets
GOOS=windows GOARCH=amd64 go build -o ~/radui-smoke/desktop-smoke-winime.exe ./examples/desktop-smoke
git checkout main     # go back when done
```

Use `widgets-winime.exe` for the popup and IME checks below (also run check 18 on
`desktop-smoke-winime.exe`). Report these results on #49 and #50, with the commit
(`git rev-parse --short desk/win-ime`).

Native popups (#49). Run `widgets-winime.exe` in a small window and open a menu or
dropdown near the bottom edge:

51. The menu extends past the window's edge and is not clipped.
52. Typing still goes to the app while the menu is open.
53. Clicking another app closes the menu.
54. Dragging the title bar closes the menu.
55. Near the taskbar, the menu flips above the anchor.
56. On a second monitor with a different scale, the menu looks sharp and sits in the
    right place.
57. Open a submenu (for example File > Recent) while the window straddles two monitors
    with different scaling, with the submenu opening on the other monitor. Expected: the
    submenu sits right next to its parent item, not shifted up or down.
58. Open a menu, then minimize the window (or let the menu be dismissed by dragging the
    title bar first), then restore it from the taskbar. Expected: the dismissed menu does
    not reappear.

IME (#50), Windows 11 with the Microsoft Japanese IME and Microsoft Pinyin, in
`widgets-winime.exe`:

59. Click a text field and type `nihongo`. Expected: hiragana shows inline in the field,
    the candidate list (Space) opens right below the caret, not at the window corner, and
    Enter commits `日本語` once, with no doubled text.
60. Type again, then press Esc repeatedly while composing. Expected: the composition
    disappears and nothing is inserted.
61. Pinyin: type `nihao`. Expected: the candidate list opens at the caret; pick `你好` with
    Space or a digit; it is committed once.
62. While composing in field A, click field B. Expected: the composition is committed
    into A exactly once (no second copy later), B gets the focus with nothing inserted,
    and the next composition opens its candidate list at B's caret. Clicking inside A
    itself while composing commits it in place. Then Tab or click to a button and type
    letters: no composition starts there, and shortcuts still work.
63. At 150% scaling (and dragging the window between monitors of different scales, if you
    have them), repeat 59 and 61. Expected: the candidate list stays at the caret.
64. In the multi-line text area compose on the 2nd or 3rd line. Expected: the candidate
    list opens under the caret's line.
65. Password field, with the Japanese IME in Hiragana mode: type `abc`. Expected: the
    field gets `abc` as dots, with no composition, no candidate list and no IME window.
    Tab back to a normal field: composition works again. Click from a composing field
    into the password field: the composition is committed in the old field and the
    password field gets nothing. (The same on macOS: the composition is committed into
    the old field and the password field stays empty: see check 83.)

## 8. Linux Wayland: GNOME and KDE

Run all of section 4 with `desktop-smoke-linux` on a GNOME Wayland session and on a KDE
Plasma Wayland session.

66. GNOME draws no title bars for apps, so radui draws its own: close, maximize and
    minimize buttons, drag to move, double-click to maximize, right-click for the
    window menu, and resize from every edge. Expected: all of them work. On KDE the
    title bar is KDE's own.
67. KDE: System Settings > Display & Monitor > Scale: 125% and 150% (issue #20).
    Expected: as check 31; the window is not blurry (no resampling).
68. GNOME: Settings > Displays > Scale 200% (and 125%/150% if fractional scaling is on).
    Same expected result.
69. Primary selection: select text in another app (do not copy), then **Read primary
    selection**. Expected: the log shows the selected text. Select text in the Source
    field and middle-click in another app's text box: it pastes.
70. Screen reader: turn on Orca (GNOME: Super+Alt+S; KDE: install `orca` and run it).
    Tab through tab 5. Expected: each control read with its name, role and value (as in
    check 37); the toast is announced.
71. If the app does not start at all, run `echo $XDG_SESSION_TYPE $WAYLAND_DISPLAY`
    and put the output in the report.

## 9. Linux X11

**Status: untested on real machines, by decision (Josh, 2026-12-12).** The X11 backend
is covered only by the automated tests in radlib-go and radui-go (fake X server unit
tests and the Xvfb end-to-end tests, run with `RADUI_E2E=1`; the IBus parts against a
fake daemon on a private dbus-daemon). Nobody is asked to run the checks in this
section (72 to 75, 90, 91 and 99 to 102); they stay here for anyone who later has an
X11 session. Release notes list X11 as untested.

Linux uses Wayland first and falls back to X11 when only `DISPLAY` is set (issue #47,
slices 1 to 4). Test it on a real X11 login ("GNOME on Xorg" or "Plasma (X11)"). To test
without logging out, run under XWayland with `RADUI_BACKEND=x11` (a test switch that
forces the X11 backend; apps do not need it):

```sh
RADUI_BACKEND=x11 ~/radui-smoke/desktop-smoke-linux 2>&1 | tee ~/smoke-linux-x11.log
```

72. The app starts and the window opens. Expected: no `no window system` error; checks
    1–12 and 14–24 behave as in section 4, including title, resize, maximize, full
    screen, minimize, focus and the keyboard.
73. Clipboard across apps (checks 16 and 17): copy from the app and paste into another X11
    app, and the other way round. Expected: the text matches exactly, accents and emoji
    included. Quit the app and paste again: the text is gone (X11 clipboards belong to the
    running app); note whether that happens.
74. Primary selection (check 69 of section 8): select text in another app and click **Read
    primary selection**; select text in the Source field and middle-click in another app.
    Expected: both work.
75. Native popup menus (checks 18–21): menus, dropdowns, context menus, submenus and
    tooltips are separate windows that may extend past the window's edge, flip near the
    screen edge, scroll if taller than the screen, and close when you click outside the
    app or press Esc. Expected: the same as on Wayland.
90. Scrolling and cursors (check 32; numbered after the Mac checks 77–89): scroll the
    event log with a touchpad (two fingers) and with a mouse wheel, also while a menu is
    open. Expected: the touchpad scrolls smoothly in small steps, one wheel notch scrolls
    one step, never two; a wheel with high-resolution scrolling may scroll in smaller
    steps. Then open a menu in another app, scroll a few notches inside that menu, move
    the pointer over the radui window, click, and scroll one notch: the log moves one
    step, not a jump for the notches scrolled in the other app's menu. Hover a text field, a link
    and a resize edge: the pointer becomes an I-beam, a hand and a double arrow (the X
    core cursor shapes, not the desktop's cursor theme: that is #35). Note the X server
    (`xdpyinfo | grep -i 'vendor string'`) and whether `xinput list` shows your touchpad.
99. Monitors and refresh rate (numbered after the Windows checks 92–98): best with two monitors, one of
    them faster than 60 Hz (`xrandr | grep '\*'` shows each monitor's rate, the one with
    `*`). Drag the window from one monitor to the other and back, scrolling the event log
    and hovering buttons on each. Expected: scrolling and hover feedback are as smooth as
    other apps on the fast monitor (not held to 60 Hz) and normal on the other. Open a
    dropdown near the bottom edge of each monitor, also with the window across the gap
    between them: the menu flips or shifts to stay on the monitor under it, not on the
    other one. Unplug or turn off a monitor (or `xrandr --output NAME --off`) with the app
    open: nothing breaks and menus still open on the remaining monitor. The scale stays
    the one from `Xft.dpi` on every monitor (X11 has no per-monitor scale). Note
    `xrandr --listmonitors` in the report.
100. Drag and drop, XDND (check 25; numbered after the RandR check 99): run check 25
    with a file manager (Files/Nautilus, Dolphin, Thunar, Nemo or Caja: one or several
    files) and with text selected in Firefox or Chromium and in a text editor (gedit,
    Kate or Mousepad), onto the drop zone and onto a text field. Expected: the zone
    highlights only while the pointer is over it, exactly under the pointer (also at a
    scale other than 1: set `Xft.dpi` to 192 with `xrdb -merge`, or use the desktop's
    scale setting, and restart the app), the log shows `dropped text/uri-list` with
    `file://` URIs and `dropped text/plain;charset=utf-8` (or `UTF8_STRING`) with the
    text, and the file manager and editor keep their files and text (a copy). Drag over
    the zone and away again without dropping, and press Esc during a drag: nothing is
    dropped. Drop the file on a text field: its path is inserted. If the build has a drag
    source (the widgets example's "Drag text out" once `desk/win-dnd` is on `main`),
    drag text out into the editor and a browser text box, drop it on the desktop or
    nowhere, and press Esc during a drag. Expected: the text arrives where it is
    dropped; nothing happens for the desktop, nowhere and Esc; the app works normally
    afterwards (clicks and hover). Note the file manager and browser versions.
101. Input method probe, IBus and Fcitx5 (issue #47, IME slice 1; numbered after the
    XDND check 100). This is not the app: it is a small test program that talks to the
    session's input method the way the X11 backend will, and logs every message. It
    only uses D-Bus, so it runs from any desktop session where the input method runs,
    Wayland or X11 (recent Fedora GNOME and KDE editions may not offer an X11 session,
    and that is fine). It needs a Japanese input method and a terminal. Build it on the
    Fedora machine from main (section 1's exports first):

    ```sh
    cd ~/src/radui-go && git fetch origin && git checkout main && git pull
    go test -c -o ~/radui-smoke/ibus-probe.test ./internal/ibus
    ```

    **A. IBus.** Install an engine if needed (`sudo dnf install ibus-mozc` or
    `ibus-anthy`), add it in Settings > Keyboard > Input Sources (Japanese (Mozc) or
    Japanese (Anthy)), switch to it with Super+Space and set Hiragana mode (the top bar
    shows あ). Then:

    ```sh
    { ibus version
      echo $XDG_SESSION_TYPE $DISPLAY $WAYLAND_DISPLAY $XMODIFIERS
      RADUI_IBUS_PROBE=1 ~/radui-smoke/ibus-probe.test -test.run TestProbe -test.v
    } 2>&1 | tee ~/ibus-probe-ibus.log
    ```

    Expected: the run ends with `PASS`; the `connected` line names an input context;
    the `SUMMARY` line shows preedits that grow to `にほん` and a commit of `日本` (or the
    engine's first candidate for にほん); the slowest answer is under 500ms. A candidate
    window may flash near the top left of the screen: that is expected.

    Then the cold run: `ibus restart`, switch the engine on again (Super+Space), and
    run the same block right away, saving to `~/ibus-probe-ibus-cold.log`. The first
    key into an engine that has just started can be slow, and that slowest answer
    decides the 500ms limit.

    **B. Fcitx5.** Best on Plasma (X11) with Fcitx5 as the input method. On GNOME on
    Xorg instead: `sudo dnf install fcitx5 fcitx5-mozc fcitx5-configtool`, then
    `ibus exit; fcitx5 -r -d` (if GNOME starts IBus again, note it and use Plasma). In
    `fcitx5-configtool` add Mozc (untick "Only Show Current Language"). A new Fcitx5
    context starts with the input method off, so the probe presses Ctrl+Space first:

    ```sh
    { fcitx5 --version
      echo $XDG_SESSION_TYPE $DISPLAY $WAYLAND_DISPLAY $XMODIFIERS
      RADUI_IBUS_PROBE=1 RADUI_IBUS_KEYS="C-space n i h o n space Return" \
        ~/radui-smoke/ibus-probe.test -test.run TestProbe -test.v
    } 2>&1 | tee ~/ibus-probe-fcitx5.log
    ```

    Expected: as for IBus. If Ctrl+Space is not your Fcitx5 trigger, put your trigger
    first instead (`C-` is Ctrl, `S-` is Shift). Then the cold run: `fcitx5 -r -d`,
    and run the same block right away, saving to `~/ibus-probe-fcitx5-cold.log`.
    Afterwards, log out and in to give GNOME its IBus back (or `pkill fcitx5;
    ibus-daemon -drx`, which under GNOME brings its own panel).

    Attach all four logs to issue #47, whether they pass or not. The machine id is left
    out of them, but the `target:` line holds the daemon's socket path, which contains
    your home directory and so your user name, and a guid; you may redact that line.
    The rest holds only bus names, the typed keys and the input method's answers.
    A log that ends in `no daemon` means the framework did not answer the IBus protocol:
    say which one, since that decides whether slice 5 (Fcitx5's own protocol) is needed.

102. Input methods in the app, IBus and Fcitx5 (issue #47, IME slice 2; numbered after
    the probe, check 101). Best on a real X11 login: GNOME on Xorg with IBus and Mozc,
    Anthy or Libpinyin, then Plasma (X11) with Fcitx5 and Mozc. Where the Fedora edition
    has no X11 login, run the app with `RADUI_BACKEND=x11` from the Wayland session
    instead and say so in the report (the candidate window may then sit off the caret,
    since XWayland and the compositor place it). Set up the input method as in check 101
    A and B, start the app as above and, before each part, note the framework and version
    (`ibus version` or `fcitx5 --version`).

    a. Run check 13 in **Text field**. Expected: while you type `nihon` the uncommitted
       text is underlined in the field (not in a separate box), the candidate window sits
       at the caret, and Enter commits `日本`. Move the window and type again: the
       candidate window follows the caret. Then at scale 2 (`xrdb -merge` with
       `Xft.dpi: 192`, restart the app): the candidate window is still at the caret.
    b. Type `nihon` (do not commit) and press Tab to the next field, or click it.
       Expected: `にほん` is committed once in the first field, never twice and never in
       the second field. Do this with every engine you have (Anthy or Mozc, Hangul,
       Libpinyin, and Fcitx5 with Mozc), and each time look at the second field after
       the Tab: it must still be empty. An engine that commits late, after the focus has
       moved, would put the text there a second time.
    c. With the input method in Japanese mode and no text field focused (click a
       button), use the app's keyboard shortcuts: menu shortcuts, then Primary+Q last.
       Expected: they work as with the input method off, no candidate window appears,
       and Primary+Q quits.
    d. In the password field type `abc` with the input method in Japanese mode.
       Expected: three dots, no composition and no candidate window.
    e. Run check 12 (accents, dead keys, the Compose key if you have one) once with the
       input method off and once on (Japanese mode, typing in Latin input mode if the
       engine has one). Expected: the same text both times.
    f. With the app open and a field focused, run `ibus restart` (Fcitx5: `fcitx5 -r
       -d`). Expected: typing keeps working (plain letters at once), and composition
       comes back after the next click into a field. If a composition was shown when
       the daemon went away, it disappears from the field.
    g. In **Text field** type `nihon` (do not commit), switch to another app
       (Alt+Tab, or click its window), switch back, click into the field and type
       `ka`. Expected: `にほん` was committed into the field when you left (it stays,
       not underlined), and `か` starts a new composition after it. Before the fix
       for #47 comment 6544 S1 the first composition vanished at the next key.
    h. In the widgets app (`examples/widgets`, Text page), Japanese mode on: type a
       name in **Your name**, then press Tab and type `pass` at once, quickly, letting
       the keys overlap as fast typists do. Expected: the name field has the name (its
       composition committed), the Password field shows four dots, no composition
       appears in the Password field and no candidate window opens for it. Try it a few
       times.

    If the preedit shows in the input method's own small window instead of the field,
    check that "embed preedit text" (IBus Preferences > Advanced, or the Fcitx5 setting
    of the same name) is on; with it off that is expected, not a bug. Report on #47 with
    the framework, version and session type (`echo $XDG_SESSION_TYPE`).

Known gaps on X11 (issue #47, later slices). Check them, note what you see, but they are
not failures:

- Frameworks that only offer XIM (uim, SCIM, Hime, gcin, nimf, kinput2) are not
  supported on X11: dead keys and Compose work, composition does not.
- A session with no window manager gets no input method on X11: the window never gets
  the keyboard focus event the input method follows (#47 comment 6585 N1). Keys, dead
  keys and Compose work.

91. Anything else that differs from Wayland, with the log (`xdpyinfo | head` and
    `echo $XDG_SESSION_TYPE $DISPLAY`) in the report.

## 10. How to report

Comment on the issue the check belongs to; anything else goes on #54.

| What | Issue |
|---|---|
| Windows results (all of section 6, including live resize, checks 46–50) | #18 |
| Pre-merge Windows popups (checks 51–58) | #49 |
| Pre-merge Windows IME (checks 59–65) | #50 |
| Mac menus, submenu click, Command-W on the last tab (checks 9, 10, 29, 33) | #19 |
| HiDPI and keyboard at 125%/150% and on Mac/Windows (checks 8, 15, 31, 35, 40–42, 67, 68) | #20 |
| VoiceOver announcement and spin button value (checks 36, 37) | #21 |
| Mac a11y tests (check 38) | #7 and #9 |
| Mac password fields (checks 77–89, 103) | #61 |
| X11 (checks 72–75, 90, 91, 99–102; untested by decision, optional) | #47 |
| Everything else | #54 |

Paste, in this order:

1. OS and version (`sw_vers`, `winver`, or `cat /etc/fedora-release` plus GNOME/KDE and
   Wayland/X11), the machine, and the display scale(s).
2. The commit you built (`git rev-parse --short HEAD` on Fedora).
3. "All passed", or the numbers of the checks that did not match, each with one line:
   what happened instead.
4. The log: the saved `smoke-*.log` file, or **Copy log** and paste.
5. A screenshot for anything visual (blurry text, a cut-off menu, a wrong colour).
6. For a crash: the terminal output. On macOS also the report in
   `~/Library/Logs/DiagnosticReports/` (`desktop-smoke-mac-*.ips`).
