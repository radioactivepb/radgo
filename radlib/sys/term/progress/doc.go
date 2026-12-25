// Package progress shows progress bars and spinners that redraw in place
// on a terminal, and prints a plain line now and then otherwise.
//
// Create a [Display] with [New], add bars with [Display.Bar] or
// [Display.Spinner], update them from any goroutine, and call
// [Display.Close] at the end:
//
//	d := progress.New(nil)
//	b := d.Bar("download", size, &progress.BarOptions{Unit: progress.Bytes})
//	io.Copy(f, b.Reader(resp.Body))
//	b.Done()
//	d.Close()
//
// # Live and plain output
//
// On a terminal (Mode Auto or Live) the bars sit at the bottom of the
// screen and redraw every Interval. A bar that is done leaves the live
// area and stays above it as a finished line. Lines written to
// [Display.Writer] also appear above the bars. A finished or failed
// bar's line is cut to the terminal's width there; write a long error to
// [Display.Writer] as well. When the output is not a
// terminal (Mode Plain, or Auto with a pipe or file), each bar prints a
// line at most every PlainInterval and one when it ends, so logs stay
// short. A bar with [BarOptions].Remove prints none when it ends well.
// Mode Live with an output that is not a terminal draws plain lines too.
//
// The live area starts on the cursor's line: end text written to Out
// before [New] with a line break, or it is replaced. [Display.Writer] is
// for whole lines, in live and plain output: text without a line break
// waits for one (or for Close, or 4 KiB). Do not prompt for input while
// a live display runs.
//
// A live display draws only what fits: bars wider than the terminal
// are cut, and when there are more bars than rows, the rest are
// counted on one line. It follows resizes: the bars are drawn again
// once the size has stopped changing for 0.3 seconds, and until then
// they stand still. Writer output and bars that end wait for that too,
// for up to three seconds: written while the size changes, they could
// erase a line above the bars. A window made too short, or so narrow that the bars wrap to
// more rows than it has, scrolls the top bars off, where they cannot
// be drawn again. The bars then stand still for up to three seconds,
// and are drawn again, all of them once, if the window has room again
// by then. Finished bars and Writer lines are held back meanwhile, in
// their order, and written when the bars are drawn again. If the
// window has not got room in that time, or more than 1 MiB is held,
// they are written and the bars are drawn in the rows there are, and
// the rows that scrolled off stay in the scrollback as a copy.
// [Display.Close] does not wait: it writes what is held and its last
// lines at once, which leaves such a copy in a window still too short.
// The cursor is not hidden unless [Options].HideCursor is set.
//
// Bars and spinners use block and braille characters, or ASCII when
// [Options].ASCII is set, TERM is "linux" (the Linux console) or the
// locale is not UTF-8.
//
// # Text
//
// Labels and failure messages lose escape sequences and controls.
// [Bar.SetText] keeps SGR colour codes and drops the rest.
//
// # Status
//
// Experimental: the Windows console has not been checked. The code that
// draws the bars there has no test; it was tried by hand on Windows 11
// before the resize fix (#105), which changed how the bars are drawn and
// has not been run on a Windows console since.
//
// On Linux it is tested through a pseudo-terminal and the
// [git.radon.win/radon/radgo/radlib/text/vt] screen, as on macOS, and it
// was run in tmux 3.4.
package progress
