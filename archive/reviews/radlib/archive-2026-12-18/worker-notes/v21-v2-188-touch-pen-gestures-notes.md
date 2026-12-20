# #188 notes (worktree /root/work/wt-v2-188-touch-pen-gestures)
Plan: 1 window API (touch.go: TouchEvent/PenEvent/GestureEvent, emulation in App, Options.NoTouchEmulation, App.TouchInput() error)
2 platform/wayland tablet.go + gesture.go bindings; 3 wayland backend wltouch_linux.go + fake tests (wlfake copied verbatim from v2-187 34b0c4f)
4 windows winpointer_windows.go (raw byte decode of POINTER_INFO); ctrl+precise wheel -> pinch
5 cocoa magnify/rotate/swipe + tablet subtype; 6 X11 unsupported (XI2.1 only, no touch)
7 widget: Root synthesizes touch pan -> precise scroll + inertia, 2-finger pinch -> widget.GestureEvent; Image zoom
Status: all slices committed & pushed (window API, wayland bindings, wayland backend+fake test, windows, macOS, widget, docs). Remaining: gates (log /root/work/v21-188-gates.log), issue comment w/ real-machine checks, worktree removal.
Left: DocView pinch zoom; X11 touch (unsupported).
Done 2026-12-17: head 36eadf5 pushed, issue comment posted, worktree removed.
- review2: 188 B1 S1 S2 pushed 23cb254; gates in /root/work/v21-188-rev2-gates.log
- review2 188 gates passed; comment on #188; worktree removed
