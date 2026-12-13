// Package ibus is a small client for the IBus input method protocol over
// D-Bus, for the X11 backend of package window. It finds the daemon
// (IBus itself, or Fcitx5's IBus frontend), creates one input context,
// sends the context's method calls and turns the context's signals into
// Events. It knows nothing about X11: keys go in as IBus keyvals, evdev
// keycodes and modifier bits.
//
// The design is in docs/x11/IME_DESIGN.md (issue #47).
//
// # Order
//
// A Client owns one dbus.Conn, read by one reader goroutine that puts
// replies and signals into one inbox, in the order the bus delivered
// them. IBus sends a key's CommitText before the answer to its
// ProcessKeyEvent, so a caller that drains the inbox sees the commit
// first. (sys/dbus.Client hands replies to the waiting Call directly and
// signals to a separate goroutine, which loses that order; this package
// does not use it.)
//
// # Blocking
//
// Calls never block the caller. Each is handed to one writer goroutine
// through a bounded queue and returns a Token at once; its answer comes
// later as a Reply event with that Token. A full queue, a full inbox,
// too many unanswered calls or a call unanswered for longer than
// Options.CallTimeout ends the connection, with a Closed event as the
// last event. Connect is bounded by its context; Start runs it on a
// goroutine of its own.
//
// # Status
//
// Experimental, internal. Slice 1 of the design: no caller in package
// window yet. Checked against a fake daemon on a private dbus-daemon
// (package ibustest); the run against a real IBus and Fcitx5 is check
// 101 of docs/desktop-testing.md.
package ibus
