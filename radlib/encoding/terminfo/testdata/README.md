# encoding/terminfo test data

- `xterm-radterm.ti`, `xterm-radterm.compiled`: RadTerm's terminfo entry
  (radterm internal/shell/terminfo, MIT, contributed with this package)
  and its compiled form. The entry says `use=xterm-256color`, so the
  compiled file also holds ncurses' xterm-256color capabilities, from the
  ncurses terminfo database (misc/terminfo.src, X11-style licence:
  Copyright 2018-2023 Thomas E. Dickey, Copyright 1998-2016,2017 Free
  Software Foundation, Inc.). Compiled with ncurses 6.4's
  `tic -x xterm-radterm.ti`; recompiling it with 6.4.20240113 gives the
  same bytes.
- `radlib-test.ti`, `radlib-test.compiled`: written for these tests, no
  outside data. 32-bit format (it has numbers past 16 bits). Regenerate
  with `tic -x -o /tmp/ti radlib-test.ti` and copy `/tmp/ti/r/radlib-test`.

Comparing with ncurses: `TERMINFO_INFOCMP_DIR=/usr/share/terminfo go test
-run Infocmp ./encoding/terminfo` (needs infocmp).
