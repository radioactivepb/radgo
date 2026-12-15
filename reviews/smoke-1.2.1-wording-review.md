# v1.2.1 smoke kit: plain-wording review (Sonnet, Dec 15 ~2:15 AM CT), condensed
Branch test/v1.2.1-smoke @ 5fa6bfe1 (radlib-go). md and both runners share the same text: fix once in the md, copy to .sh/.ps1.
Top fixes (most important first):
1. MG2/WG2/FG2 (RTL gallery): rewrite steps 2-7. Name the toolbar row; ask "Undo tip points [l]eft/[r]ight?". Colour dot: say "red, then yellow or orange", not "dark red/olive". Slider: "number one higher after Left", no "40 of 100". Calendar: "month goes to the EARLIER month". Copies -5 -> 1 "is correct, PASS". Add one line: the window is flipped on purpose.
2. MG3/WG3/FG3 wrapping: drop "empty space smaller than next word"; the pass test is only "no letter cut off at the edge"; explain "rows"; Josh can't read Arabic/Hebrew.
3. M9/M10 (Japanese input): define the input icon and where it is; "Japanese letters (like にほん)" not "kana"; "a floating list of word choices" not "candidate list"; use "delete" key on Mac; M10 FAIL uses "or"; make "type in another app" a numbered step.
4. M11 emoji: fallback "Edit > Emoji & Symbols"; "picker may not open in Password box: PASS".
5. M13/W15/F18 big-file typing: measurable FAIL ("wait more than ~half a second for a letter", "keeps moving >1 s after letting go"); Mac key names (delete, Cmd+Up); no "line break".
6. FG4/WG4 code editor: split into small items each with do/see/FAIL; exact numbers ("press Ctrl-Z 5 times", "label says 5 selected"); define "flicker above the bottom scroll bar".
7. One window name everywhere, exactly as in the title bar ("radui-go widgets" vs "widgets"); one menu-bar term on the Mac.
8. F12/F13/F14/F15/F16/F17 Fedora: no jargon (kscreen-doctor, plasmashell, notification server, Dolphin without "file manager"); F13 md must mention the "restart the panel?" question; F14 KDE 6 path is System Settings > Startup and Shutdown > Autostart (check); F16 ask only "Did the RED window close?"; F17 Orca: don't require exact spoken letters; add how to turn Orca off.
9. W13 (Windows Japanese IME): explain JPN + A/あ indicator; "back to the language shown at the start". W16 scale: give more than 10 s; fallback if 125% missing. WG2 "Enter" not "Return".
10. "How to run it": one copy-paste block per machine; no `git show > file` (PowerShell 5 writes UTF-16: run the .ps1 from the checkout); one work dir name; say where to send the report.
11. Mark the "Automatic items: what they check" section "for developers, Josh can skip". Add a mapping of Dec 14 IDs to new IDs.
12. Fedora README dnf line: add wl-clipboard orca python3-pyatspi libsecret glibc-devel.i686. Mac: where to find display scale.
13. Automate where possible: F2 pop-up question via dbus-monitor; F16 already prints RESULT; M9/W13 overlap with automatic M3/W9.
