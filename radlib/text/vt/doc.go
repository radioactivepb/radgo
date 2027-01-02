// Package vt implements a terminal emulator core: an escape sequence
// parser and a screen model that understands the subset of xterm a shell
// and common TUI programs need, with scrollback and reflow, selection and
// search, OSC 8 links, OSC 133 shell integration marks, left and right
// margins, kitty graphics, sixel and iTerm2 inline images, and the kitty
// keyboard protocol's modes. Package keys, below it, turns key presses into
// the bytes a terminal sends.
//
// The front end owns the pty. It feeds the program's output to
// [Screen.Write], writes what [Options.OnReply] receives back to the pty,
// and draws [Screen.Line] (or [Screen.ViewLine] when scrolled back):
//
//	s := vt.NewScreen(80, 24, &vt.Options{
//		OnReply:    func(reply []byte) { pty.Write(reply) },
//		Scrollback: 10000,
//	})
//	s.Write(outputFromThePty)
//	for y := range 24 {
//		for x, c := range s.Line(y) {
//			draw(x, y, s.CellText(c), c.Style) // Width 0: the right half of a wide character
//		}
//	}
//
// A Screen is not safe for concurrent use: feed it and read it from one
// goroutine, or under one lock. Callbacks (OnReply, the clipboard handler,
// PointerShapeKnown) run inside the call that causes them: Write and
// [Screen.Resume], and for OnReply also [Screen.SetColors],
// [Screen.ReportSize] and [Screen.ClipboardReply]. So they must not take a
// lock that is held around these calls, and must not call what changes the
// Screen, except ClipboardReply. Only OnResume comes from another goroutine.
//
// What a Screen returns can be its own memory: slices of cells, placements,
// images and the map of [Screen.UserVars]. Don't modify it, and use it only as
// long as the method's documentation says.
//
// Decoding a large image takes long: a PNG of 4K a third of a second. With
// [Options.OnResume] Write does not wait for it. The screen then keeps the
// output that comes after the image until the front end calls
// [Screen.Resume]:
//
//	OnResume: func() { ui.Post(func() { s.Resume(); redraw() }) },
//
// [Screen.SetTracer] shows what a program sends, piece by piece, and which
// sequences the Screen does not know.
//
// Grapheme clusters and character widths come from unicode/segment and
// unicode/width, and sixel decoding from image/sixel.
//
// # Text of other sizes
//
// With [Options.TextSizing] programs can send text of other sizes, by
// kitty's text sizing protocol (OSC 66). A piece of text then takes a
// block of cells, up to 49 wide and 7 high. [Screen.SizedText] says of
// each of them which text and size it is and where in the block the cell
// lies; a front end draws the text once over the block, cut to the cells
// that hold it. The rows of a block can be partly in the history. Copying
// and searching find the text once, in the block's first cell.
//
// Writing over or erasing a cell of a block removes the block. What of it
// is in the history already stays there, and a block that scrolls down
// partly off the screen keeps the rows still on it. Resize keeps the text:
// blocks of one row wrap like a wide character, and rows with taller ones
// stay as they are when the new width has room for them. If it has not,
// their text becomes normal text. A block can be left cut where Resize cuts
// rows: on the alternate screen, at the bottom, and where the shell draws
// again.
//
// One text has at most 4096 bytes, as the protocol says; a longer one is
// shown at the normal size. A Screen keeps 16 MiB of different texts and
// sizes, with 128 bytes counted for each besides its text, which is about
// 130,000 short ones. Those that no cell refers to are reclaimed, and if
// that does not make room, new text is shown at the normal size.
//
// # Lines of double width and height
//
// With Options.LineSizes a program can give lines twice the width, or twice the
// width and height (DECDWL, DECDHL), and Screen.LineSize tells the front end
// which are so. Their text wraps in the middle of the screen. Resize keeps such
// a line while its text has room in half of the new width; if it has not, the
// line becomes normal text.
//
// # Right-to-left text
//
// The cells lie in the order of the text, in which programs send it. With
// Screen.SetBidi the front end draws Hebrew and Arabic in the order that
// Screen.Order gives, which follows the Unicode bidirectional algorithm and
// the freedesktop specification for terminals
// (https://terminal-wg.pages.freedesktop.org/bidi/). Programs can turn that off
// (CSI 8 l), make paragraphs go from right to left (CSI 2 SP k) or let their
// first letters decide (CSI ? 2501 h). These hold for all lines of the screen,
// the main or the alternate one, and not for each paragraph as in the
// specification: a program can't mix them. The modes to mirror line drawing
// (2500) and to swap the arrow keys (1243) are not supported, nor is SPD.
//
// # Differences from xterm and kitty
//
// What the public test suites esctest and vttest (for xterm) and kitty's own
// tests show to be different. radlib/internal/vtsuite runs them, and its testdata
// names each test.
//
// Not supported:
//
//	CSI ? 3 h, CSI ... $ |      132 columns: DECCOLM (modes 40 and 95 too), DECSCPP
//	CSI ? 45 h, CSI ? 41 h      reverse wraparound, the more fix
//	CSI ? 2 l, ESC Z            VT52 mode, DECID
//	CSI ... " p                 operating levels (DECSCL); ESC SP G and 8-bit controls
//	ESC ( ) * + and a letter    character sets but ASCII (B) and line drawing (0)
//	ESC V, ESC W                guarded areas (SPA, EPA); DECSCA is supported
//	OSC 5, 105, 4 from 256 on   special colours; also colours given as CIE or TekHVC
//	DCS $ q                     DECRQSS for DECSASD, DECSSDT, DECSLPP, DECSNLS
//	CSI ? 53 n, 62, 63, 75, 85  reports of a locator, macros, checksums, sessions
//	CSI n + T                   scrolling back rows from the history (kitty)
//	CSI > ... SP q              more than one cursor (kitty)
//	CSI ? 2033 h                reports whether the window can be seen (kitty)
//
// On purpose:
//
//	CSI ... t, CSI 20 t, 21 t   programs neither move the window nor read its title
//	CSI ... * y, CSI ... # |    nor what others have written (DECRQCRA, XTREPORTSGR)
//	CSI c, CSI > c              DA1 and DA2 say VT220, with what a Screen has
//	CSI n b                     REP repeats the last character also after a control
//	OSC 4;n;rgbi:...            is taken as it is, without X11's gamma
//	ESC # 3 to ESC # 6          cells right of the middle are erased, and the cursor never goes
//	                            there; ED from the first column on makes its line normal too
//	F3 with Shift, Alt, Ctrl    CSI 1;n R as in xterm; kitty sends CSI 13;n ~
//	a full row                  CUB, BS and IND after it work as in xterm, not as in kitty
//	letters and their accents   are composed (NFC); a cell keeps 16 combining characters
//	U+00AD, U+200B              a soft hyphen takes a cell, a zero width space is dropped
//	images with a number (I=)   get ids from 2147483649 on
//
// # Security
//
// Everything Write receives is untrusted: a program on another machine
// (over ssh) controls it. Write must not panic on it, and what it keeps
// is bounded:
//
//   - CSI parameters are capped at 32 a sequence and each at about a
//     million; a sequence with more than four intermediate bytes is
//     ignored.
//   - An OSC string over 8 MiB, and a DCS or APC string over about 85 MiB
//     (64 MiB of image data in base64), is dropped whole. Only a kitty
//     command for a larger image as plain pixels (f=24, f=32), within
//     Options.MaxImageBytes, may have as much as those pixels take. An
//     image sent in chunks can hold what came before, up to the same
//     limit, and one more string. Of a kitty command's control data at
//     most 64 KiB is read; one with more is ignored. The
//     parser lets go of a big string's buffer once the string ends or is
//     too long. An OSC with an iTerm2 image may have 85 MiB too, and an
//     iTerm2 image sent in parts 64 MiB once decoded from base64.
//   - Images: at most [DefaultMaxImageBytes] (64 MiB) of decoded pixels a
//     screen ([Options.MaxImageBytes]), 4096 images, 4096 placements,
//     4096 virtual ones and 4096 relative to another (up to 8 levels deep),
//     1000 frames an image, and 1000 cells either way for one placement. The oldest images and placements are dropped
//     first. One image may take at most that whole budget as RGBA (4 bytes
//     a pixel); its size is checked before it is decoded and a larger one is refused (kitty:
//     EFBIG; sixel: drawing past the limit is dropped; iTerm2: not shown), so decoding one
//     allocates at most a few times that. A zlib stream that inflates past
//     64 MiB (Options.MaxImageBytes if that is less), or the size of the
//     pixels asked for if that is more, is refused too. Sixel drawing is bounded in work (pixels
//     painted over and over stop being drawn).
//   - Work on images: decoding, reading files, copying frames and
//     scrolling rows for a tall image is counted as bytes of pixels, a
//     PNG two to four times, a JPEG, GIF or TIFF about the same and a
//     sixel twice. A JPEG counts for each of its scans, and may have 4,
//     or 30 if it is progressive. After an allowance of 256 MiB (four times
//     Options.MaxImageBytes if that is more), each byte written pays
//     for 256 bytes and each second for 256 MiB. Past that a kitty
//     command gets EBUSY and a sixel or iTerm2 image is not drawn. Data
//     in shared memory or a temporary file that is removed after
//     reading counts as written.
//   - A file is waited for for a second, as it can be on a network mount
//     whose server is gone. While two such files are still without an answer
//     others are refused.
//   - With [Options.OnResume], one image is decoded at a time, and at most
//     8 MiB of output, and one Write, are kept meanwhile. Past that Write
//     waits for the image.
//   - Titles, notifications, user variables, colour, title and pointer
//     stacks, prompt marks and command events are each bounded; history is
//     [Options.Scrollback] lines.
//
// Replies never echo a control character or free text from the request, so
// a query cannot type a command into the shell: what they repeat are names
// the terminal knows, ids of a restricted form, and hex or base64. Images
// are read from files only when [Options.FileMedia] allows it, and then only
// regular files outside /proc, /sys and /dev.
//
// Grapheme clusters and OSC 8 link URIs are interned in tables of each
// Screen's own, which keeps a Cell small (20 bytes now): a Cell's Rune (when [IsCluster])
// and its Link are ids in the Screen that produced the cell, and mean
// nothing in another; [Screen.CellText], [Screen.ClusterText] and
// [Screen.LinkURI] read them. Each table holds up to 2^20 clusters, and
// 65535 links with 16 MiB of URIs. When one is full, ids no cell refers to
// any more are reclaimed (on the screens, in the history, and for links in
// the cursors); if none can be, a mark that would make a new cluster is
// dropped and a new link shows as plain text. One pane filling its tables
// does not affect another.
//
// Because ids are reclaimed once no cell of the Screen uses them, a Cell
// copied out by the caller (a renderer's cache of the last frame, say) may
// read as different text or another link after later Writes. Read ids only
// from cells the Screen still holds, or copy the text out when the cell is
// taken.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"),
// but for the names marked Experimental: those that no app uses or that are
// new, and the calls that take a new size
// when the shell draws its prompt again ([Screen.ResizeAtRedraw],
// [Screen.SetShellEditing], [Screen.PtySized] and what belongs to them) or say
// which shell that is ([Screen.SetShell]), which still change with the shells
// they follow.
//
// The package comes from RadTerm (internal/vt), where it is the terminal
// every window runs. Besides RadTerm's own tests and daily use it is checked
// with the public test suites esctest and vttest and with kitty's own tests:
// what differs is not supported or on purpose, and listed under "Differences
// from xterm and kitty". They don't cover sixel and iTerm2 pictures, the
// shell integration, and most of reflow, which are the least checked parts.
//
// The promise is for the Go API: names, types and what their documentation
// says. What a Screen makes of the bytes that a program sends, and what it
// answers, follows xterm, kitty and the shells and is no part of it. A
// sequence may be taken differently, be supported or be answered in any
// release when that is closer to them or safer. The same goes for the
// differences listed above, for how Resize and the prompt calls tell a prompt
// from output, and for the limits under "Security". The changelog says when.
package vt
