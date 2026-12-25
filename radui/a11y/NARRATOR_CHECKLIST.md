# Narrator and NVDA checklist for the Windows adapter

The UI Automation adapter (`a11y/uia*.go`) has been tested against the
package's fake UI Automation on every OS. Its tests with a real UI
Automation client (`RADUI_E2E=1`, step 2) run on the GitHub Windows
runners (amd64, 386 and arm64) on every push and pass there; those
runners have no screen reader and no real user input. This is its
first run with Narrator and NVDA, and the first on a real desktop. Every step is numbered: report a failure as "step 14 failed:
Narrator said ..., expected ...". Steps marked "y/n" need only a yes or
no; the rest need a short note.

Spoken text varies with the Windows version and the screen reader's
verbosity. Order and exact wording do not matter; what matters is that
the role, name, value and state are all there and right.

Machines: the Windows 11 arm64 PC (Snapdragon) is enough. Step 27
repeats a few steps with the 386 build (x86 emulation).

## A. Setup

1. On the Fedora machine, from the repository root, build the gallery
   for each architecture:

   ```sh
   for a in arm64 amd64 386; do
     GOOS=windows GOARCH=$a CGO_ENABLED=0 go build -o widgets-$a.exe ./radui/examples/widgets
     GOOS=windows GOARCH=$a CGO_ENABLED=0 go test -c -o a11y-$a.exe ./radui/a11y
   done
   ```

   Copy `widgets-arm64.exe`, `widgets-386.exe` and `a11y-arm64.exe` to
   the PC (section 2 of `radui/docs/desktop-testing.md` has how).
2. In PowerShell on the PC, run the automated gates first:

   ```powershell
   $env:RADUI_E2E = "1"
   .\a11y-arm64.exe -test.v -test.run "TestUIAGateA0$|TestUIAAdapterE2E|TestWinUIAPopupE2E|TestWinUIATableE2E" 2>&1 | Tee-Object a11y-e2e.log
   ```

   Expected: PASS for each. Send `a11y-e2e.log` whatever the result:
   gate A0 logs facts the design needs (UIA_DESIGN.md table 12.3).
3. Start the gallery: `.\widgets-arm64.exe`. The window "radui-go
   widgets" opens on the Controls tab. Click it once.
4. Narrator: Ctrl+Win+Enter turns it on and off. Caps Lock or Insert is
   the Narrator key ("Narrator" below). Narrator+Right and Narrator+Left
   move by element in scan mode; Tab moves keyboard focus.
5. NVDA, for section E only: download the installer from nvaccess.org,
   start it and choose "Continue running" (a temporary copy; nothing is
   installed). Insert or Caps Lock is the NVDA key. Ctrl+Alt+N starts
   it, NVDA+Q quits.

## B. Controls (Narrator)

6. Tab through the first ten controls. Narrator says each name and type
   ("Clear, button"). y/n
7. Space on a checkbox: "checked" or "not checked". Arrows on a slider:
   the new value. Space on a radio button: "selected". y/n
8. Type "hello world" in a text field. Left: Narrator reads the
   character. Ctrl+Left: the word. Narrator+I (read current line): the
   line. y/n
9. Tab to a password field and type. Narrator says "password" and never
   the text. y/n
10. Expand and collapse a tree item with Right and Left. "Expanded" and
    "collapsed" are said. y/n
11. Tab to a list and move with the arrows. Narrator says each item and
    "selected". y/n

## C. Menus, lists and tooltips (Narrator)

12. Open the app menu with Alt and the arrow keys. Narrator says "menu"
    and each item as you arrow. y/n
13. Open a submenu with Right. Its items are read. Escape closes it,
    then the menu; focus is read again. y/n
14. Open a combo box with Alt+Down, arrow through the items, press
    Enter. Each item is read, then the new value. y/n
15. With a menu open, turn on Narrator's mouse mode (Narrator+Num Lock,
    or check that "Have Narrator read and interact with the screen using
    the mouse" is on) and move the mouse over the items. Each item is
    read; nothing says "pane" or "window" with no name. y/n
16. Open a menu near the bottom of the screen, so it reaches past the
    window. Arrow to the last item. It is read (not skipped as
    offscreen). y/n
17. Hover a control with a tooltip. Note whether Narrator reads it.

## D. Inspect or Accessibility Insights (gut check)

18. With a menu open, look at the tree in Accessibility Insights (or
    Inspect from the Windows SDK). The menu is one Menu element under
    the desktop, with its items; there is no extra empty window. The
    top-level window's children do not include the menu. Note what you
    see.
19. Select a menu item in the tree: its highlight rectangle sits on the
    item. With a second monitor at another scale (optional), repeat with
    the menu on that monitor.
20. Busy (radui #335, owed from phase 2): on an element that is busy,
    AriaProperties shows "busy=true". y/n

## E. NVDA (temporary copy)

21. Repeat step 6 with NVDA. y/n
22. Repeat step 8 with NVDA (NVDA+Up arrow reads the line). y/n
23. Repeat steps 12 and 13 with NVDA. y/n
24. Repeat step 15 with NVDA's mouse tracking (on by default). y/n
25. Quit NVDA (NVDA+Q).

## F. Report

26. Paste `a11y-e2e.log` and the step numbers that failed, with what was
    said, into the radgo issue for #36.
27. With `widgets-386.exe`: repeat steps 6 and 12. y/n

## G. Tables and scrolling (radgo #65, Narrator and NVDA)

Use the Data tab of the gallery, which has a table of 500 files. Report
with F.

28. Tab into the table and arrow down a few rows. Then move by cell with
    Ctrl+Alt+Right, Left, Down and Up (the same keys in Narrator and
    NVDA). Each move says the cell's text with its row number, column
    number or column name. y/n
29. Ctrl+Alt+Down past the last row in view. Note whether it stops there
    or the table scrolls on: rows out of view have no cells until
    scrolled to.
30. In Accessibility Insights (or Inspect), select the table. It has the
    Scroll, Grid and Table patterns; RowCount is 500 and ColumnCount 3.
    Call SetScrollPercent(-1, 50): the table scrolls to the middle and
    the scroll bar follows. y/n
31. Select a row that is partly out of view and call ScrollIntoView. The
    row comes into view, and the selection and focus stay. y/n

## H. Lists in a document (radgo #300, Narrator and NVDA)

On the Markdown tab of the gallery, add this to the end of the source:
`- first item`, `- see [the docs](https://example.com)`, then
`  - nested` (two spaces first) and `1. one`, each on a line of its own
with a blank line before the `1.`.

32. In scan mode, go Down through the preview. Each item is one stop, as
    "bullet, first item, 1 of 2" (order and wording may differ), with no
    stop on a bullet or number alone. y/n
33. The same Up. Scan mode stays on at every item. y/n
34. The second item says its link, and the link is found with scan
    mode's link key (K) and followed with Enter. The nested item and
    "1. one" are read once each. y/n

## I. Terminal (radgo #544, Narrator and NVDA)

Use the check program (`check544`, a shell in a
`widget/terminal` View). Wait for the prompt after each step.

35. Type `echo hello`. Each letter is said once, by the reader's own
    typing echo. y/n
36. Enter. "hello" and then the prompt are read once, without a key. y/n
37. Run `ping -n 4 127.0.0.1`. Each reply is read, and none is cut off by
    the next. y/n
38. Run a command that lists 300 lines. The first 100 rows are read and
    then the last 20. Any key stops it, and the terminal is not slow. y/n
39. Left arrow through a typed command: each letter is said. y/n
40. In PowerShell, in a folder with only `Documents` starting with
    "Doc", type `cd Doc` and Tab. The name is read once ("Documents"),
    and no typed letter twice, also when you type fast. y/n
41. Erase it and press Up. The recalled command is read, or its words
    that differ from what was there. y/n
42. Copy `echo pasted` and paste it (Ctrl+Shift+V): it is read once. y/n
43. Run `Write-Host -NoNewline "Checking... "; sleep 2; Write-Host "ok"`.
    "Checking..." is read, and 2 seconds later "ok" and the prompt. y/n
44. Run `1..20 | % { Write-Host -NoNewline "`r$_ MB"; sleep 1 }`. No more
    than the first number is read, and then the prompt. y/n
45. In PowerShell run `Read-Host -AsSecureString` and type z q x j. Each
    time "star" is read and not the letter, as in Windows Terminal. y/n
