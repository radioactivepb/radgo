# VoiceOver checklist for the macOS adapter

The NSAccessibility adapter (`a11y/nsax_darwin.go`) is tested in-process
(`RADUI_E2E=1 go test ./a11y`). This list is for a run with VoiceOver
itself; [radui/README.md](../README.md) says what the last runs covered,
under Known gaps. Every step is numbered: report failures as "step 14
failed: VoiceOver said ..., expected ...". "VO" below means Control-Option
held together.

Spoken text varies a little with the macOS version and VoiceOver's
verbosity settings (Settings > Accessibility > VoiceOver > Open VoiceOver
Utility > Verbosity). Order and exact wording do not matter; what matters
is that the role, name, value and state are all there and right.

## A. Setup

1. On the branch, check the adapter's pure tests pass on the Mac:
   `CGO_ENABLED=0 go test ./a11y ./widget` (the darwin-only
   `TestAXDisclosureTriangle` and `TestAXAnnouncement` run here).
2. Run the in-process AppKit test: `CGO_ENABLED=0 RADUI_E2E=1 go test
   -run TestNSAccessibility -v ./a11y`. Expected: PASS (it now also
   checks that elements are accessibility elements).
3. Build and start the gallery from the repository root:
   `CGO_ENABLED=0 go build -o /tmp/widgets ./examples/widgets && /tmp/widgets`.
   The window "radui-go widgets" opens on the Controls tab.
4. Click the window once so it is the key window.
5. Turn VoiceOver on: Command-F5 (or Touch ID button pressed three
   times). Expected: VoiceOver says "VoiceOver on", then names the app
   and window, "radui-go widgets".
6. Keyboard quick reference: VO-Right / VO-Left move to the next or
   previous element; VO-Space presses; VO-Shift-Down enters a group
   (interact), VO-Shift-Up leaves it; VO-U opens the rotor (Left/Right
   choose a list, Escape closes); VO-Command-Space opens the Actions
   menu of the current element; VO-F3 describes the element under the
   VoiceOver cursor; Tab moves keyboard focus (VoiceOver follows it).

## B. Window and top-level navigation

7. Press VO-Shift-Home (or VO-Home) to go to the window's start, then
   VO-Right repeatedly. Expected: you reach the menu bar ("File, menu
   item"... inside an "menu bar"), the toolbar, the tab group, and the
   status bar. Nothing is skipped silently and VoiceOver never says
   "empty group" for the whole window.
8. Open the rotor (VO-U) and choose "Window Spots" or "Landmarks" (or
   any list). Expected: the rotor opens and lists something from the
   window; no hang. Escape.
9. Press VO-U, choose "Headings". Expected: "Buttons", "Toggles",
   "Values", "Pickers" listed (Controls tab headings). Escape.

## C. Menu bar (in-window)

10. Move the VoiceOver cursor to "File". Expected: "File, menu item"
    (and "has popup" or "collapsed").
11. VO-Space on "File". Expected: the File menu opens; VoiceOver moves
    to or announces the menu or its first item. Record what it says.
12. Press Down. Expected: "New, Ctrl+N" (shortcut may come as a hint
    after a pause), then Down again: "Open…", "Save As…", "Recent"
    (with "submenu" or "has popup"), "Quit".
13. On "New" press VO-Space. Expected: menu closes, status bar text
    becomes "New" (VO-Right to the status bar to check: "New, status"
    or similar).
14. Open View (VO-Space on "View"). Expected: "Dark mode, menu item"
    with an unchecked state ("unchecked" or no tick). Escape.

## D. Toolbar

15. VO-Right into the toolbar. Expected: "toolbar". VO-Shift-Down
    to interact.
16. First item. Expected: "New, button" spoken ONCE (the tooltip is
    the same text and must not be read again as a hint).
17. VO-Right through: Open, Save, (separator, may be skipped), Undo,
    Redo, Bold, Italic, Link, "Search, text field" (or "search text
    field"), Delete, Settings. Expected: each named, role "button".
18. On "Save" press VO-Space. Expected: a toast "Saved" appears and
    VoiceOver announces "Saved" without moving its cursor (new
    announcement code). FAIL if silent.
19. On "Delete" press VO-Space. Expected: announces "Item deleted".
20. On the search field type "abc" (VO cursor on it, then just type;
    if keys don't reach it, press Tab until VoiceOver says "Search").
    Expected: each letter echoed; status bar shows "Search: abc" after
    a pause. VO-Shift-Up to leave the toolbar.

## E. Controls tab

21. VO-Right to the tab group. Expected: "tab group" with tabs
    "Controls, selected, tab, 1 of 7" (the "1 of 7" may be missing),
    "Text, tab", ..., "Theme, tab".
22. Into the Controls page (it is a scroll area: "scroll area").
    Expected: "Buttons, heading level 2".
23. "Normal, button". VO-Space. Expected: status bar "Normal clicked".
24. "Primary, button". Optionally "default button". VO-Space:
    "Primary clicked".
25. "Flat, button", with hint "A flat button" after a pause (VO-Shift-H
    reads the hint).
26. "Disabled, dimmed, button" (or "unavailable"). VO-Space. Expected:
    nothing happens, status bar unchanged.
27. "Themed, button". "Confirm…, button": VO-Space opens a dialog.
    Expected: "Cancel, button", and then "Delete file? dialog. This
    cannot be undone." (the title may also be said before "Cancel"); the
    text "This cannot be undone." is reachable with VO-Right; buttons "Cancel", "Delete".
    VO-Space on Cancel. Expected: dialog closes, status "Confirmed:
    false", focus returns to "Confirm…".
28. "Toggles, heading". "Check me, unchecked, checkbox". VO-Space.
    Expected: "checked", status "Checkbox: true".
29. "Wi-Fi, off, switch" (or "toggle button" / "checkbox, switch").
    VO-Space. Expected: "on".
30. "One, selected, radio button" (or "checked"), "Two, radio button",
    "Three, radio button". VO-Space on Two. Expected: Two selected, One
    not; status "Radio 2". (A "2 of 3" position is not exposed; note if
    VoiceOver says one anyway.)
31. "Values, heading". Slider: "40, slider" (it has no name; record
    what it says). VO-Shift-Up/Down or VO-Up/VO-Down while
    interacting (or the Actions menu, VO-Command-Space > Increment).
    Expected: value goes up/down by 1 and is spoken; the label next to
    it and the progress bar change.
32. Label "40" read as static text. Progress bar: "progress indicator,
    40 percent" or "0.4". Record the exact speech: a raw 0.4 is a
    finding.
33. "Size:" text, then "Medium, pop up button". VO-Space. Expected: a
    menu with "Small", "Medium" (checked), "Large" opens; VoiceOver
    reaches the items; picking "Large" closes it and the button now
    says "Large"; status "Dropdown: 2".
34. Accessibility Inspector check for step 33 (see section L): while the
    menu is open, the pop up button's AXExpanded is 1; after it closes,
    0.
35. "Pickers, heading". "Due:" then the date picker: "<today's date>,
    pop up button". VO-Space. Expected: a calendar opens (a group named
    by month and year, "Previous month" / "Next month" buttons, day
    cells named by full date like "Wednesday, December 9, 2026",
    today's cell "selected"). Escape closes it.
36. "Colour:" then "#2670de, menu button" (or "pop up button").
    VO-Space. Expected: a colour picker opens: a saturation "slider",
    hue slider (0 to 360), alpha slider, a list of swatches named by
    hex. VO-Space on a swatch: the button's name changes to that hex.
    Escape.
37. Expander "More: toasts and icons". Expected: "More: toasts and
    icons, collapsed, disclosure triangle" (new mapping). VO-Space.
    Expected: "expanded", and the content appears after it.
38. Inside: "Toast, button": VO-Space. Expected: announcement "Copied
    to the clipboard". "Toast with action": announces "Note moved to
    the bin"; the toast's "Undo" button is reachable with VO-Right
    while it shows. "Warning toast": announces "Disk almost full: 2 GB
    left" and stays.
39. The icon grid: each icon "Add, image" etc. (named by icon name,
    no repeated hint).

## F. Text tab

40. VO-Left/Right to the tab list, VO-Space on "Text". Expected: "Text,
    selected, tab"; page content changes; "Controls" is no longer
    selected.
41. "Text input, heading". "Your name, edit text" (placeholder as the
    name). Interact or Tab into it, type "Ann". Expected: letters
    echoed; Left and Right (without VO) say the letter the caret passes,
    Shift-Right "n selected"; Enter: status
    "Hello, Ann".
42. Tab to "Password, secure text field". Type "abc". Expected:
    VoiceOver says "bullet" (or a click, or nothing) per key, never the
    letters, also when Left and Right move the caret.
43. Tab to the text area: "text area" (or "edit text"), reads its
    contents from the start "Type here...". Ctrl-Option-Right/Left move
    by word, VO-Shift-Up/Down... Expected: line navigation with Up/Down
    arrows reads the current line.
44. The rich text, which takes the keyboard focus: a group named
    "Rich text mixes bold, ...". VO-Shift-Down: the text before the
    link, "link, links", the text after it. VO-Space on the link.
    Expected: status "Link: https://example.com". VO-Shift-Up.

## G. Lists tab

45. Go to "Lists" tab. The big list: "list" or "table" (macOS is shown a
    table that calls itself a list, issue #272; record which word is
    said) with rows "Row 1", "Row 2"... VO-Shift-Down to interact,
    VO-Down through rows.
46. Tab to the list (keyboard focus), press Down. Expected: VoiceOver
    follows the focused row ("Row 2, selected" or similar). VO-Space on
    a row selects it; status "1 rows selected".
47. The tree: "table, No selection" (not "empty") with the rows "src",
    "docs" and "go.mod". VO-Shift-Down, then VO-Down and VO-Up read each
    row once, "src, collapsed" and so on (issue #246). VO-Shift-Up.
    With the keyboard on the tree, Right on "src" says "row 1 expanded",
    Left "row 1 collapsed".
48. With the VoiceOver cursor on "src", VO-\ opens it ("expanding src")
    and closes it again; "main.go" under it is at "level 1". Then open
    another tab while the keyboard is on a row: the app goes on.
48b. In the big list, VO-Down past the last row in view: the list scrolls
    along and each row is read once, in order (issue #249). VO-End
    goes to "Row 100000" and VO-Home to "Row 1" (issue #272).
48c. `go run ./examples/lists`, two lists of 500 rows (issue #272).
    a. "Lines": VO-Shift-Down, VO-End says "Line 500", VO-Home "Section
       1" (a heading), VO-Down goes on from there past the last row in
       view, each row once. On "Line 101", which is "Section 2", it says
       "heading". VO-Space on a line: the text below the lists says that
       it is selected. VO-Shift-Up.
    b. "Tasks", rows of a text, a check box and a button: the same keys,
       "Task 500" and "Task 1". VO-Down past the last row in view scrolls
       and says the next task, none left out or read twice.
    c. On a row of "Tasks", also one that has just scrolled into view,
       VO-Right goes to "Done, unchecked, checkbox" and "Edit, button"
       (after VO-Shift-Down if VoiceOver asks to interact with the cell),
       and VO-Space on them checks the box and presses the button.
    d. Tab to "Tasks", press Down: VoiceOver says the row. Leave the
       keyboard there and go down with VO-Down for 60 rows: the cursor
       does not jump back.
48d. Lists that are menus stay lists: the suggestions of a combo box, the
    commands of the command palette, the menus.
49. The reorder list: rows "1. Write the plan" ... reachable.

## H. Data tab

50. "Data" tab. Table: "table" with column headers "Name", "Size",
    "Kind" (sort buttons) and rows "file-000.txt, 1, text" etc.
    VO-Shift-Down, then VO-Down: each row is read once, and VO-Space
    selects the one the cursor is on. VO-Right goes on to the row's
    other cells. Going down past the last row in view scrolls the table,
    and no row is left out or read twice (issue #249).
50b. In a TreeTable: rows that have others under them say "collapsed" or
    "expanded", and VO-\ opens and closes them (issue #249).
51. VO-Space on the "Size" header. Expected: rows re-sort; header hint
    "sorted ascending".
52. Splitter between table and form: "splitter" with a value; VO
    actions Increment/Decrement (VO-Command-Space) move the divider.
53. Form: label "Copies", then the spin box: "Copies, 1, incrementor"
    (or "stepper"; named by the form label, new). Tab into it, press
    Up. Expected: "2" spoken; status "Copies: 2". Actions menu offers
    Increment/Decrement and they work.
54. "Scale" spin box: "Scale, 100, incrementor".
55. "Working" switch: "Working, off, switch" (named by the form label,
    new). VO-Space. Expected: "on" and the spinner below becomes a
    "busy indicator" (or "progress indicator, busy"). VO-Space again:
    the busy indicator disappears.

## I. Markdown tab

56. "Markdown" tab: a text area with the source and, beside it, the
    preview: "Markdown, heading level 1", paragraphs, then the text
    before the link, "link, links" and the text after it, each on its
    own VO-Right with no group to enter (issue #467), task checkboxes ("Task lists, checked" / unchecked), quote, table,
    code. Record anything read as an empty group.
56b. Add to the source `- first item`, `- see [the
    docs](https://example.com)` and `  - nested` (two spaces first),
    each on a line of its own. VO-Right through the preview. Expected:
    "list", then each item once, with its bullet ("bullet, first
    item"), and no stop on a bullet alone. The second item holds its
    text, its link and the nested list, and each can be reached
    (VO-Shift-Down into the item), the link said as a link (#467).
    Record what an item with something under it says, and whether its
    text is said twice.

## J. More tab

57. "More" tab: "Pickers" heading, an inline calendar (group named
    "December 2026" with the days as buttons) and an inline colour picker.
    VO-Space on a day: status "Calendar: <date>"; it becomes
    "selected".
58. Image: "image" (unnamed; a finding if VoiceOver says nothing
    useful). The badge "3" as text.
59. Tab bar: "tab group" with "main.go, selected, tab", "README.md,
    tab" with hint "modified", "notes.txt, tab". VO-Space on
    notes.txt: selected, status "Tab: notes.txt". (Closing a tab is not
    possible with VoiceOver yet: known gap.)
60. "New tab, button": adds "untitled 1, selected".
61. "Popover, button": VO-Space opens a popover with "Popover"
    heading, text, "Notifications, off, switch". Escape closes it.
62. "Prompt…": a dialog "Rename" with text field "notes.txt" text;
    Escape cancels.
63. "Custom dialog…": dialog "Text size" with a slider and "Cancel",
    "Apply"; Apply closes it with status "Size: 14".
64. Code editor: a text area with the Go sample.

## K. Focus and window behaviour

65. Press Tab repeatedly from the top of the window. Expected: every
    Tab is followed by VoiceOver speaking the newly focused control
    (AXFocusedUIElementChanged works). Write down any step where it
    stays silent or speaks a stale element.
66. Switch to another app (Command-Tab) and back. Expected: VoiceOver
    names the window again and the focused control.
67. Resize the window bigger and smaller. Then VO-F3 on a button.
    Expected: the VoiceOver cursor box sits on the button (frames
    follow layout).
68. Open a second toast and wait for it to vanish. Expected: no crash,
    VoiceOver cursor survives (destroyed elements).
69. Turn VoiceOver off (Command-F5) and on again while the app runs.
    Expected: the app keeps working and is read again after on.
70. Quit the app with File > Quit while VoiceOver is on. Expected: no
    crash report.

70a. In `examples/composer`, press Shift-Tab until the keyboard is on a
    toolbar button, then move the VoiceOver cursor alone (VO-Right) to
    the message field and type, without Tab or a click. Expected: the
    letters arrive in the field (issue #244).
70b. In the gallery's "Lists" tab, move the VoiceOver cursor over the
    lists, the tree and the tab bar and back. Expected: it never jumps
    or sticks, no row gets selected, no tab opens by itself.

## L. Accessibility Inspector (Xcode > Open Developer Tool >
Accessibility Inspector)

71. Start the gallery with `RADUI_A11Y=1 /tmp/widgets` (VoiceOver off;
    the variable makes the adapter run without it). In the Inspector,
    pick the target "widgets" and use the pointer (crosshair) on the
    "Normal" button. Expected: the hierarchy shows AXApplication >
    AXWindow > ... > AXButton "Normal". Known gap: hit testing only
    reaches top-level elements, so the pointer may select a container;
    navigate down in the hierarchy pane instead and note it.
72. On "Normal": Basic: Label "Normal", Role AXButton, Enabled yes.
    Actions: exactly "Press". Record if it also lists Increment,
    Decrement, Show Menu, Cancel, Raise etc. (the open question from
    PLAN: whether NSAccessibilityElement lists every perform method).
73. Press "Perform" for AXPress in the Inspector. Expected: status bar
    "Normal clicked".
74. Slider: Role AXSlider, Value 40, Min 0, Max 100; Actions Increment,
    Decrement, both work from the Inspector.
75. "Check me": Role AXCheckBox, Value 0/1 follows clicks. "Wi-Fi":
    AXCheckBox subrole AXSwitch.
76. Expander header: Role AXDisclosureTriangle, Value 0 closed, 1 open.
77. Text field "Your name": Role AXTextField, Value is the text,
    Number of Characters and Selected Text Range follow typing (UTF-16
    counts: type "é😀", expect 3 characters).
78. Password: subrole AXSecureTextField, Value empty.
79. Frames: turn on "Show element frame" (the highlight); select a few
    elements in the hierarchy; the highlight must sit on the control,
    not mirrored vertically and not offset by the title bar.
80. The Inspector's Audit (warning triangle > Run Audit) on the window.
    Save or screenshot its list; elements without labels are expected
    for the slider, progress bar and images.
81. Inspector Notifications (or Settings > "Show notifications"), if
    your Xcode has it: clicking a checkbox posts AXValueChanged; Tab
    posts AXFocusedUIElementChanged; a toast posts
    AXAnnouncementRequested.

## M. When something fails

82. Crash: the report is in `~/Library/Logs/DiagnosticReports/`, file
    `widgets-<date>.ips` (or under Retired/). Attach it. Also copy the
    terminal output (a Go panic prints there).
83. Hang or silence: open Console.app, press Start streaming, filter
    `process:widgets` and also `process:VoiceOver` and
    `subsystem:com.apple.Accessibility`; reproduce, then save the log
    (select all, copy).
84. Wrong speech: note the step, what VoiceOver said (VoiceOver
    Utility > Verbosity > Show caption panel shows it as text: turn it
    on with VO-Command-F10), and an Accessibility Inspector screenshot
    of the element.
85. Run `sw_vers` and note the macOS version and Mac model with the
    report.

## N. Terminal (radgo #544, #545)

Use the check program (`check544`, a shell in a
`widget/terminal` View). Wait for the prompt after each step.

- N1. On focus VoiceOver calls the terminal "edit text", not "text". y/n
- N2. Type `echo hello`. Each letter is said once. y/n
- N3. Left arrow through it: each letter the cursor moves to is said. y/n
- N4. Return. "hello" and then the prompt are read, the prompt not before
  the output. y/n
- N5. `sudo -k; sudo true`: "Password:" is read. What is typed there is
  not read. y/n
- N6. `less /etc/services`: the first page is read, Space reads the next
  page, and after `q` only the prompt is read, not the earlier screen. y/n
- N7. Quick navigation (Left and Right together) and VO-arrows still go
  through the terminal's lines. y/n
- N8. `mkdir -p /tmp/n8/Documents; cd /tmp/n8`, then type `cd Doc` and
  Tab. "Documents/" is read once, not also as "uments/", and no typed
  letter twice, also when you type fast. y/n
- N9. Control+U, then Up. The recalled command is read once. y/n
- N10. Copy `echo pasted` and paste it (Command+V): it is read once. y/n
- N11. `printf 'Checking... '; sleep 2; echo ok`: "Checking..." is read,
  and 2 seconds later "ok" and the prompt. y/n
- N12. `for i in {1..20}; do printf "\r$i MB"; sleep 1; done`: no more than
  the first number is read, and then the prompt. y/n
- N13. Fill the window (`seq 1 40`), go to another app and back, and
  between two terminals of one window: the name and the prompt are read,
  then nothing more. VO-A still reads all rows. y/n
