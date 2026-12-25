// Package appctl asks another running program to do something with
// itself, as the person using the desktop could: to quit, so that it can
// save first, or to come to the front.
//
//	// Ask the old copy to go before it is replaced.
//	err := appctl.AskQuit(ctx, old) // a proc.Process, from proc.List
//	switch {
//	case errors.Is(err, appctl.ErrRefused):
//		return errors.New("close the program first")
//	case err != nil:
//		return err
//	}
//	err = proc.WaitExit(ctx, old.PID)
//
// Neither function forces anything. To end a program that does not listen,
// with everything it started, use sys/proc.EndTree.
//
// # What each system can do
//
//	            AskQuit                          BringToFront
//	macOS       its Quit menu item               yes
//	Windows     as the Restart Manager asks      not yet
//	Linux, BSD  not possible                     KDE Plasma only
//
// Where a system cannot, the error matches errors.ErrUnsupported.
//
// On macOS only an application can be asked: a command-line program has
// ErrNoApp. A nil error from AskQuit means the request went out, not that
// the program quit; a program that asks about unsaved work, or refuses,
// cannot be told apart from one that is slow.
//
// On Windows AskQuit first asks every top-level window of the program,
// hidden ones too (WM_QUERYENDSESSION with ENDSESSION_CLOSEAPP), so a
// program that only has a notification area icon is asked as well. If one
// says no, or does not answer in time, all are told that the session is
// not ending and nothing else happens. If all agree they are told to end
// (WM_ENDSESSION), and visible windows that are still there are closed
// (WM_CLOSE), where a program may still ask about unsaved work. Only the
// windows that exist are asked: a program that is still starting may open
// more later, and can be asked again. A program with no window of its own,
// such as a console program, has ErrNoApp. A program running as administrator
// cannot be asked by one that is not (fs.ErrPermission).
//
// On Linux and the BSDs a program cannot raise another's window through
// Wayland. BringToFront has KWin do it, with a script loaded over D-Bus
// for as long as the call takes; it unminimizes and activates the normal
// windows of the process, also ones that appear within 1.5 seconds (the
// window of a program that was just started again often comes late). So it
// takes 1.5 seconds. In a Flatpak sandbox it needs permission to talk to
// org.kde.KWin, and is not tested there.
//
// # Time
//
// A context without a deadline is given 10 seconds, so a program that
// hangs cannot block a call for ever. A context that is cancelled before its
// deadline ends the call all the same; on Windows each window that has not
// answered keeps a goroutine waiting until the deadline. All functions are
// safe for concurrent use.
//
// # Status
//
// Experimental: new in 0.7.
package appctl
