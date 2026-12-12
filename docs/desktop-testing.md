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
    exist (macOS, Linux Wayland) it may extend past the window's edge. Make the window
    small, move it near the bottom of the screen and open it again: the menu must flip
    or slide to stay on the screen. Known bug: a menu taller than the screen is cut off
    and its last items cannot be reached (#56); note how many items you can see.
19. Open the **Dropdown**, pick Option 20 with the mouse, then with the keyboard
    (focus it, Alt+Down or Space, arrows, Enter). Expected: `dropdown: Option 20` each time.
20. Right-click on an empty part of a page, and again near the bottom-right corner of the
    window. Expected: a context menu with "Context menu: first", "Context menu: second"
    and a "More" submenu; choosing an item logs it. On Linux, known bug #55: the app
    may quit at once with `broken pipe` in the terminal; if it does, note it and restart.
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
    then goes back to the desktop's choice on the next desktop change.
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

## 6. Windows 10 and 11

Run all of section 4 with `desktop-smoke.exe` (issue #18). These are known gaps on
Windows; check them, note what you see, but they already have issues:

- Menus, dropdowns and tooltips are drawn inside the window and are cut off at its edge
  (#49). Check 18's "past the window edge" does not apply.
- Drag and drop does not work yet (#52): check 25 is expected to do nothing.
- Narrator reads nothing (#51): skip screen-reader checks.
- The IME candidate window may not sit at the caret (#50): note where it appears.
- The window does not redraw while you drag its edge or title bar (#48): content
  catches up when you let go. Note if it never catches up.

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

## 7. Linux Wayland: GNOME and KDE

Run all of section 4 with `desktop-smoke-linux` on a GNOME Wayland session and on a KDE
Plasma Wayland session.

46. GNOME draws no title bars for apps, so radui draws its own: close, maximize and
    minimize buttons, drag to move, double-click to maximize, right-click for the
    window menu, and resize from every edge. Expected: all of them work. On KDE the
    title bar is KDE's own.
47. KDE: System Settings > Display & Monitor > Scale: 125% and 150% (issue #20).
    Expected: as check 31; the window is not blurry (no resampling).
48. GNOME: Settings > Displays > Scale 200% (and 125%/150% if fractional scaling is on).
    Same expected result.
49. Primary selection: select text in another app (do not copy), then **Read primary
    selection**. Expected: the log shows the selected text. Select text in the Source
    field and middle-click in another app's text box: it pastes.
50. Screen reader: turn on Orca (GNOME: Super+Alt+S; KDE: install `orca` and run it).
    Tab through tab 5. Expected: each control read with its name, role and value (as in
    check 37); the toast is announced.
51. If the app does not start at all, run `echo $XDG_SESSION_TYPE $WAYLAND_DISPLAY`
    and put the output in the report.

## 8. Linux X11

X11 support is being built (issue #47) and may not work yet. If your login screen offers
an X11 session ("GNOME on Xorg" or "Plasma (X11)"), log in to it and start the app.

52. Expected today: the app exits at once with `desktop-smoke: no window system: ...`.
    Once #47 lands: the window opens and checks 1–17 work; popups, IME and drag and drop
    come in later #47 slices. Paste whatever the terminal says.

## 9. How to report

Comment on the issue the check belongs to; anything else goes on #54.

| What | Issue |
|---|---|
| Windows results (all of section 6) | #18 |
| Mac menus, submenu click, Command-W on the last tab (checks 9, 10, 29, 33) | #19 |
| HiDPI and keyboard at 125%/150% and on Mac/Windows (checks 8, 15, 31, 35, 40–42, 47, 48) | #20 |
| VoiceOver announcement and spin button value (checks 36, 37) | #21 |
| Mac a11y tests (check 38) | #7 and #9 |
| Context menu crash on Linux (check 20) | #55 |
| Long menu cut off (check 18) | #56 |
| X11 (check 52) | #47 |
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
