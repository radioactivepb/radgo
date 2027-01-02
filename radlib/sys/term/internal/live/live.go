// Package live keeps a region of rows at the bottom of a terminal's
// output and redraws it in place: the line editor's prompt and text, or
// progress bars. Output written above the region with WriteAbove scrolls
// up and the region is drawn again below it.
//
// Rows are written with explicit line breaks and with the terminal's
// autowrap off, so a row takes one screen row even when the window has
// become narrower than the region was told. Callers cut long lines into
// rows of at most the terminal width (ansi.Rows).
//
// # Resizing
//
// To redraw, the region must know how many screen rows lie between the
// cursor and its first row. While the window keeps its size that is a
// count of the rows drawn. A resize breaks the count: most terminals
// wrap the rows again (reflow), some cut them (xterm), a shorter window
// scrolls rows away, and all of it happens before the program hears of
// it, often several sizes at once. A count that is too small leaves a
// copy of the region's top above every redraw, and one that is too
// large erases output.
//
// So callers do not draw when the size changes (Resize), only when it
// has stopped changing for a moment (Settle): the count worked out for
// one size is wrong when the terminal is at the next one already, and
// during a drag of the window's edge it mostly is. The first draw after
// a Resize works out where the region's top went, from the rows as they
// were drawn and the new width. If something must be drawn before the
// size has settled (output above, a bar that ends), that draw leaves
// the cursor, hidden, on the region's first cell. A reflow keeps
// the cursor on its text, and a line's first cell stays the line's
// first cell, so for the draws that follow the count is zero whatever
// the terminal did. The region never draws more rows than the window
// has, as rows that scroll off the top cannot be erased any more.
//
// A window made shorter than the region, or narrower so that the region
// wraps to more rows than the window has, scrolls the region's top
// away, where the cursor cannot go. A draw then could only replace the
// rows left on the screen, and the rows above would be a copy of the
// region's top as soon as a taller window brings them back from the
// scrollback. So a draw that changes nothing writes nothing while the
// top is out of reach, and a Patient caller's draws all wait (see
// Draw): the next draw that reaches the top replaces every row.
//
// # Drawing while the size changes
//
// A caller that can read the terminal's answers may draw during a drag
// too (Live). Once the cursor is parked no count is needed, so all it
// takes is to get it from its text to the region's first cell with a count
// that is known to be right. After the first Resize the region hides the
// cursor and asks the terminal for its size, without moving (Probe). The
// answer tells how the rows are wrapped, and the next write holds the move
// up and the question again: a terminal handles one short write at one
// size, so the second answer says whether the count was right when the
// move was made (Answer). If the window had become wider or narrower
// between the two, the cursor is on a cell of the region that is known, and
// it goes on from there. To stay inside the region, where that holds, the
// count is the one for a somewhat wider window, and the right one only for
// the last row or so, when two answers in a row give the same width. If the
// window became wider even so, the cursor is above the region, where the rows
// are not known, and goes down as far as the region can be (short): that may
// leave the region's top as a copy, but erases no output. Draws while the size
// changes then do not scroll (draw), and when it has settled the cursor is put
// back on its text.
//
// What stays: a draw that must be made while the top is out of reach
// (a key, output above) leaves the rows that scrolled away as a copy.
// tmux scrolls the top away sooner: it keeps the cursor on its screen
// row, so rows that wrap above the cursor push the rows above them off
// the top, also when there are free rows below (a region near the top
// of a pane). A draw
// that cannot wait while the size changes may count wrong. Under tmux,
// which tells a program its size up to 250 ms late, the region parks
// the cursor at the first size of a drag (Park); a draw that cannot
// wait and still finds it on its text goes up only as far as is safe
// at any width, and may leave the top rows of text that was wrapped as
// a copy. And terminals differ in where they
// put a cursor that stands after text which, at the new width, fills
// its row to the last cell: the region takes it to stay on that row
// (see wrapped), and on a terminal that moves it to the next row the
// region's first row stays as a copy.
package live

import (
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Region is the live rows. It is not safe for concurrent use.
type Region struct {
	// Hidden says the caller keeps the cursor hidden. If it is not set,
	// the region hides the cursor while it is parked (see the package
	// comment).
	Hidden bool
	// Size, if set, asks the terminal for its size now. The region
	// calls it before every draw and in Settle, as the last size it
	// was told of may be an old one already.
	Size func() (cols, height int, ok bool)
	// Patient says that a draw may be left out while the region's top is
	// above the window (see Draw): what the rows show can wait until
	// the window is tall enough again. Progress bars set it, for a few
	// seconds at a time. A line editor does not, as typed text must
	// show.
	Patient bool
	// Live says that the caller draws while the size changes, once the
	// cursor is parked: it calls Probe after a Resize, hands the
	// terminal's answers to Answer, and draws when Parked reports true.
	// Asked is called for every question written ("CSI 18 t").
	Live  bool
	Asked func()

	w      io.Writer
	cols   int
	height int // the window's rows, 0 if not known
	model  ansi.Model
	rows   []string // as last drawn
	cont   []bool   // cont[i]: the caller's text goes on from rows[i] to the next
	joined []bool   // joined[i]: as drawn, the terminal wrapped rows[i] to the next
	drawn  int      // the width rows were drawn for
	first  int      // the caller's row that rows[0] is, when not all fit
	crow   int      // where the caller wants the cursor, in rows
	ccol   int
	at     int // the row of rows the cursor is on
	cx     int // and the cell of that row
	up     int // screen rows from the cursor up to the region's top

	asked request  // the caller's rows that are on the terminal, as given to Draw
	want  *request // a draw that was left out (see Draw), for WriteAbove
	sized bool     // the size changed since reveal was last called

	resizing bool // between Resize and Settle
	parked   bool // the cursor is on the first cell of rows, hidden
	moved    bool // the size changed since the cursor was put on its text
	noReflow bool // the terminal cuts rows on a resize (xterm)
	late     bool // the terminal tells its size late (tmux)
	last     bool // SettleNow was called: no draw parks the cursor
	fresh    bool // late, but the size just told is the terminal's: Park may
	hid      bool // Probe hid the cursor

	// Live: a question is on its way. The cursor was on cell fromX of row
	// from when it was written, and went up steps rows with it if moving is set,
	// or down to the region's top from above it if over is.
	asking       bool
	from, fromX  int
	steps        int // how many rows up
	moving, over bool
	lo, hi       int // the least and the greatest width in this resize
	width        int // the last answer, 0 for none since the cursor was put on its text
	room         int // screen rows from the region's top that it has now, for a draw that does not scroll
}

// request is what a caller gave to Draw.
type request struct {
	rows       []string
	cont       []bool
	crow, ccol int
}

// New returns an empty Region that writes to w, for a terminal cols
// cells wide and height rows high (0 if not known) that counts width
// with model m.
func New(w io.Writer, cols, height int, m ansi.Model) *Region {
	return &Region{
		w: w, cols: max(cols, 1), height: max(height, 0), model: m,
		noReflow: cutsRows(), sized: true,
		// tmux gives a program a new size at once, and then no other
		// for 250 ms.
		late: os.Getenv("TMUX") != "",
	}
}

// cutsRows reports a terminal known to cut rows when its window gets
// narrower, where most wrap them again: xterm, which names itself in
// XTERM_VERSION. A terminal multiplexer inside it does its own
// wrapping.
func cutsRows() bool {
	return os.Getenv("XTERM_VERSION") != "" && os.Getenv("TMUX") == "" && os.Getenv("STY") == "" && os.Getenv("ZELLIJ") == ""
}

// Cols returns the width the region was last told.
func (r *Region) Cols() int { return r.cols }

// Height returns the height the region was last told, 0 if not known.
func (r *Region) Height() int { return r.height }

func csi(b *strings.Builder, n int, final byte) {
	if n <= 0 {
		return
	}
	b.WriteString("\x1b[")
	if n > 1 {
		b.WriteString(strconv.Itoa(n))
	}
	b.WriteByte(final)
}

// clear moves to the region's top-left cell and erases from there to the
// end of the screen.
//
// The erase is sent one cell to the right, and the first cell is erased
// after it: tmux takes "erase below" in the screen's first cell for
// clearing the screen and keeps a copy of the screen in its history, a
// copy of the prompt for every key when the prompt is on the first row.
func (r *Region) clear(b *strings.Builder) {
	r.locate()
	r.erase(b)
}

// locate works out how many screen rows up the region's top is (r.up),
// for the terminal's size as it is now. It returns how many rows of the
// region are surely above the screen's top, where the cursor cannot go:
// more rows lie above the cursor's than the window has above its last.
func (r *Region) locate() (lost int) {
	fresh := false
	if r.sync() {
		// The terminal has a new size that the caller has not told
		// of yet: this draw could not wait. After a quiet time that
		// size is the terminal's also where sizes are told late.
		fresh = !r.resizing
		if !r.last {
			r.resizing = true
		}
		if !r.parked {
			r.moved = true
		}
	}
	r.fresh = false
	if r.moved {
		r.moved = false
		sure := true
		switch {
		case r.noReflow:
			// The rows are where they were.
		case (r.resizing || r.last) && r.late && !fresh:
			sure = false
			// A draw that could not wait for the size to settle,
			// where the size is told late, and Park did not come
			// first. The width may be another by now, so go up only
			// as far as the region reaches at any width: a row for
			// each line above the cursor's. Rows of the region above
			// that stay as a copy, but no output is erased.
			r.up = 0
			for _, joined := range r.joined[:r.at] {
				if !joined {
					r.up++
				}
			}
		case r.asking && r.moving:
			r.up = r.unanswered()
		default:
			_, r.up = r.wrapped(r.cols)
		}
		if sure && r.height > 0 {
			lost = max(r.up-(r.height-1), 0)
		}
	}
	return lost
}

// look brings the console's window to the cursor (reveal) before the
// first output after a change of size. Not before every output: a user
// who has scrolled the classic console up to read is not pulled back by
// each tick of a progress bar.
func (r *Region) look() {
	if r.sized {
		r.sized = false
		reveal(r.w)
	}
}

// erase moves up to the region's top (locate) and erases from there.
func (r *Region) erase(b *strings.Builder) {
	r.look()
	b.WriteByte('\r')
	csi(b, r.up, 'A')
	b.WriteString(strings.Repeat("\n", max(-r.up, 0)))
	b.WriteString("\x1b[C\x1b[J\x1b[1K\r")
	r.up = 0
}

// draw writes rows from the region's top and puts the cursor at (crow,
// ccol), or parks it while the window is being resized.
//
// Where a row is full and its text goes on in the next, the terminal
// wraps it (autowrap), so that a terminal that reflows keeps the two as
// one line and wraps it well at any width without help; only if every
// terminal agrees on the row's width (sureWidth). Every other
// line is written with autowrap off and ends with a line break. While
// the window is being resized every row is: the terminal may be
// narrower by now than the region knows, and a row that wrapped by
// itself there would not be counted.
func (r *Region) draw(b *strings.Builder) {
	awm := true
	// Live, while the size changes: no line feed, as one on the last row
	// of a window that is shorter than the region knows would scroll the
	// region's top away. Rows that do not fit then write over one another
	// until the next draw.
	still := r.resizing && len(r.rows) <= r.room
	r.room = 0
	if still {
		b.WriteString("\x1b7")
	}
	wrap := func(on bool) {
		if on != awm {
			awm = on
			if on {
				b.WriteString("\x1b[?7h")
			} else {
				b.WriteString("\x1b[?7l")
			}
		}
	}
	r.joined, r.drawn = r.joined[:0], r.cols
	for i, row := range r.rows {
		// The next row is written with autowrap on too, so both must
		// be of sure width.
		join := !r.resizing && i+1 < len(r.rows) && r.cont[i] && sureWidth(row) && sureWidth(r.rows[i+1]) &&
			ansi.Width(row, r.model) == r.cols && ansi.Width(r.rows[i+1], r.model) > 0
		// Autowrap stays on for the last row of a wrapped line too:
		// its first character is the one that wraps.
		wrap(join || i > 0 && r.joined[i-1])
		b.WriteString(row)
		if !join && i+1 < len(r.rows) {
			if still {
				b.WriteString("\r\x1b[B")
			} else {
				b.WriteString("\r\n")
			}
		}
		r.joined = append(r.joined, join)
	}
	if still {
		b.WriteString("\x1b8") // some terminals restore autowrap too
	}
	wrap(true)
	last := max(len(r.rows)-1, 0)
	crow, ccol := r.crow, r.ccol
	if r.resizing && len(r.rows) > 0 {
		if !r.parked && !r.Hidden {
			b.WriteString("\x1b[?25l")
		}
		r.parked = true
		crow, ccol = 0, 0
	} else {
		// With no rows the cursor is on the region's first cell as
		// it is, and there is nothing to hide it for.
		r.unpark(b)
	}
	if !still {
		csi(b, last-crow, 'A')
	}
	b.WriteByte('\r')
	csi(b, ccol, 'C')
	r.at, r.cx, r.up = crow, ccol, crow
	r.asking, r.over, r.width = false, false, 0
}

// sureWidth reports whether every terminal gives the text of row the
// width that ansi.Width does: it holds only characters below U+0300
// (no combining marks, no emoji) and East Asian ideographs, kana and
// hangul syllables. A row of other text is not left to the terminal to
// wrap: where the terminal counts an emoji narrower than the region
// does, the row would not be full, the next would not start a new
// screen row, and the region would count a row too many.
func sureWidth(row string) bool {
	for _, c := range ansi.Strip(row) {
		switch {
		case c < 0x300,
			c >= 0x3041 && c <= 0x30ff && c != 0x3099 && c != 0x309a, // kana
			c >= 0x3400 && c <= 0x4dbf, c >= 0x4e00 && c <= 0x9fff,   // ideographs
			c >= 0xac00 && c <= 0xd7a3: // hangul syllables
		default:
			return false
		}
	}
	return true
}

func (r *Region) unpark(b *strings.Builder) {
	if (r.parked || r.hid) && !r.Hidden {
		b.WriteString("\x1b[?25h")
	}
	r.parked, r.hid = false, false
}

// fit keeps of rows what the window has room for, with the cursor's row
// among them, and returns the cursor's row in what is kept.
func (r *Region) fit(rows []string, cont []bool, crow int) int {
	crow = min(max(crow, 0), max(len(rows)-1, 0))
	n := len(rows)
	if r.height <= 0 || n <= r.height {
		r.first = 0
	} else {
		// Scroll as little as shows the cursor's row.
		r.first = min(r.first, crow, n-r.height)
		r.first = max(r.first, crow-r.height+1)
		n = r.height
	}
	r.rows = append(r.rows[:0], rows[r.first:r.first+n]...)
	r.cont = r.cont[:0]
	for i := range n {
		r.cont = append(r.cont, r.first+i < len(cont) && cont[r.first+i])
	}
	return crow - r.first
}

// Draw replaces the region's rows and puts the cursor at row crow,
// column ccol (cells) within them. Each row must fit the width. cont[i]
// says that rows[i] and the next are one line of text cut in two (by
// ansi.Rows); cont may be nil or short. When there are more rows than
// the window has, only as many are drawn, the cursor's row among them.
//
// One draw is left out. When the window has become so short that the
// region's top is above it, the cursor cannot get there: a draw would
// erase and draw only the rows still on the screen, and the rows above
// would stay as they are, a second copy of the region's top once a
// taller window brings them back from the scrollback. If nothing but
// the size has changed (the same text, the cursor on the same
// character), or the caller is Patient, Draw writes nothing then. The
// terminal shows the old rows as it wrapped them, with the cursor on
// its text, and the first draw that reaches the top again replaces all
// of them.
func (r *Region) Draw(rows []string, cont []bool, crow, ccol int) error {
	req := request{slices.Clone(rows), slices.Clone(cont), crow, ccol}
	var b strings.Builder
	if lost := r.locate(); lost > 0 && (r.Patient && !r.last || r.same(req)) {
		// As after Resize: the next draw works out where the top is.
		// WriteAbove, which cannot wait, draws these rows and not the
		// ones cut for the old width.
		r.moved, r.want = true, &req
		return r.back()
	}
	r.asked, r.want = req, nil
	if r.Live && r.resizing && r.parked {
		r.room, _ = r.wrapped(r.cols)
		if r.height > 0 {
			r.room = min(r.room, r.height)
		}
	}
	r.erase(&b)
	r.crow, r.ccol = r.fit(rows, cont, crow), max(ccol, 0)
	r.draw(&b)
	_, err := io.WriteString(r.w, b.String())
	return err
}

// same reports whether req shows what the rows on the terminal show
// (the last request drawn), cut for another width or not: the same
// lines of text with the cursor on the same cell of them. Not while the
// cursor is parked.
func (r *Region) same(req request) bool {
	if r.parked || len(r.rows) == 0 || len(r.asked.rows) == 0 {
		return false
	}
	have, hl, ho := logical(r.asked, r.model)
	want, wl, wo := logical(req, r.model)
	return hl == wl && ho == wo && slices.Equal(have, want)
}

// Waiting reports whether the last Draw was left out because the
// region's top is above the window (see Draw).
func (r *Region) Waiting() bool { return r.want != nil }

// OutOfReach reports whether the region's top is above the window as
// the terminal is now, so that a draw or output above would leave the
// rows that scrolled off as a copy. It is for a caller that can hold
// output back until then: the window may have shrunk since the last
// Draw, and Waiting does not know. It writes nothing.
func (r *Region) OutOfReach() bool {
	if r.locate() == 0 {
		return false
	}
	r.moved = true // as in Draw: the next look works it out again
	return true
}

// logical joins the rows of req that its cont says are one line cut in
// two, and returns the lines without their escape sequences, and the
// line and the cell of it that the cursor is on.
func logical(req request, m ansi.Model) (lines []string, line, cell int) {
	rows, cont := req.rows, req.cont
	crow := min(max(req.crow, 0), max(len(rows)-1, 0))
	var b strings.Builder
	cells := 0
	for i, row := range rows {
		if i == crow {
			line, cell = len(lines), cells+max(req.ccol, 0)
		}
		row = ansi.Strip(row)
		b.WriteString(row)
		cells += ansi.Width(row, m)
		if i >= len(cont) || !cont[i] || i == len(rows)-1 {
			lines = append(lines, b.String())
			b.Reset()
			cells = 0
		}
	}
	return lines, line, cell
}

// WriteAbove writes p above the region and draws the region again below
// it. Line feeds in p are written as CR LF, so it works in raw mode, and
// a missing final line feed is added.
func (r *Region) WriteAbove(p []byte) error {
	var b strings.Builder
	r.clear(&b)
	s := strings.ReplaceAll(strings.ReplaceAll(string(p), "\r\n", "\n"), "\n", "\r\n")
	b.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		b.WriteString("\r\n")
	}
	if w := r.want; w != nil {
		// The rows of a draw that was left out: those on the terminal
		// may be cut for another width.
		r.asked, r.want = *w, nil
		r.crow, r.ccol = r.fit(w.rows, w.cont, w.crow), max(w.ccol, 0)
	} else if r.height > 0 && len(r.rows) > r.height {
		// The window is shorter than when the rows were drawn.
		lo := min(max(r.crow-r.height+1, 0), len(r.rows)-r.height)
		r.rows = append(r.rows[:0], r.rows[lo:lo+r.height]...)
		r.cont = append(r.cont[:0], r.cont[lo:lo+r.height]...)
		r.first, r.crow = r.first+lo, r.crow-lo
	}
	r.draw(&b)
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Clear erases the region and leaves the cursor where it started. The
// region is empty afterwards.
func (r *Region) Clear() error {
	var b strings.Builder
	r.clear(&b)
	r.rows, r.first, r.crow, r.ccol, r.at, r.cx = nil, 0, 0, 0, 0, 0
	r.asking, r.over, r.width = false, false, 0
	r.asked, r.want = request{}, nil
	r.unpark(&b)
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Done leaves the rows on the screen as ordinary output and puts the
// cursor at the start of the line below them. The region is empty
// afterwards.
func (r *Region) Done() error {
	var b strings.Builder
	if len(r.rows) > 0 {
		down := len(r.rows) - 1 - r.at
		if r.sync() && !r.parked {
			r.moved = true
		}
		r.look()
		if (r.moved || r.parked) && !r.noReflow {
			// The terminal has wrapped the rows again since they
			// were drawn.
			total, up := r.wrapped(r.cols)
			if r.parked {
				up = 0
			}
			if r.asking && r.moving {
				up = r.unanswered()
			}
			down = total - 1 - up
		}
		csi(&b, down, 'B')
		b.WriteString("\r\n")
	}
	r.unpark(&b)
	r.rows, r.first, r.crow, r.ccol, r.at, r.cx, r.up = nil, 0, 0, 0, 0, 0, 0
	r.asking, r.over, r.width = false, false, 0
	r.asked, r.want = request{}, nil
	r.resizing, r.moved, r.last = false, false, false
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Resize tells the region the terminal's new size: cols cells wide and
// height rows high (0 if not known). It reports whether that is a new
// size. If it is, the caller calls Settle and draws when no other size
// has come for a moment, and until then draws only what cannot wait.
//
// The next draw works out where the region's top went. Terminals that
// reflow (VTE, kitty, iTerm2, Apple's Terminal, Windows Terminal, tmux)
// wrap the rows already drawn again, so the rows above the cursor may
// take more screen rows now; the draw goes up that far before it
// clears. On a terminal that does not reflow and is not known for it
// (cutsRows) that draw may also clear rows of earlier output just above
// the region, once for each time the size settles.
func (r *Region) Resize(cols, height int) bool {
	cols, height = max(cols, 1), max(height, 0)
	if cols == r.cols && height == r.height {
		return false
	}
	r.size(cols, height)
	// The first size after a quiet time is one that tmux tells at once.
	r.fresh = r.late && !r.resizing
	r.resizing = true
	// A parked cursor is on the region's first cell, wherever that is
	// now. Otherwise it is on its text, which may have moved.
	r.moved = !r.parked
	return true
}

// Park moves the cursor to the region's first cell and hides it, if the
// terminal tells its size late (tmux) and the size Resize was just
// given is the first after a quiet time. Callers call it after a
// Resize that reported a new size.
//
// tmux gives a program the first new size at once and holds back those
// that follow for up to 250 ms. So this is the one moment of a drag at
// which the region knows the terminal's width, and can work out where
// its top is; a draw that has to come later in the drag (output above,
// a bar that ends) finds the cursor parked and needs no width. Nothing
// is drawn: the rows stay as the terminal has wrapped them.
func (r *Region) Park() error {
	fresh := r.fresh
	r.fresh = false
	if !fresh || r.parked || len(r.rows) == 0 || !r.moved {
		return nil
	}
	up := r.at
	if !r.noReflow {
		_, up = r.wrapped(r.cols)
	}
	if r.height > 0 && up > r.height-1 {
		// The region's top is above the window: the cursor would stop
		// at the window's first row, and the draws that follow would
		// take that row for the top (see Draw).
		return nil
	}
	r.look()
	var b strings.Builder
	b.WriteByte('\r')
	csi(&b, up, 'A')
	if !r.Hidden {
		b.WriteString("\x1b[?25l")
	}
	r.parked, r.moved, r.at, r.cx, r.up = true, false, 0, 0, 0
	_, err := io.WriteString(r.w, b.String())
	return err
}

// sync asks the terminal for its size and reports whether it is not
// the size the region has.
func (r *Region) sync() bool {
	if r.Size == nil {
		return false
	}
	cols, height, ok := r.Size()
	if !ok || cols < 1 {
		return false
	}
	cols, height = max(cols, 1), max(height, 0)
	if cols == r.cols && height == r.height {
		return false
	}
	r.size(cols, height)
	return true
}

// size takes the terminal's new size.
func (r *Region) size(cols, height int) {
	if !r.resizing {
		r.lo, r.hi = r.cols, r.cols
	}
	r.lo, r.hi = min(r.lo, cols), max(r.hi, cols)
	r.cols, r.height, r.sized = cols, height, true
}

// Check asks the terminal for its size (Size) and takes a new one as Resize
// does. It reports whether there was one. A caller whose draw can wait calls
// it before the draw: the terminal may have a size that the program has not
// heard of yet.
func (r *Region) Check() bool {
	if r.Size == nil {
		return false
	}
	cols, height, ok := r.Size()
	return ok && cols >= 1 && r.Resize(cols, height)
}

// Unsure reports whether a draw now might erase output above the region, or
// leave a copy of its top: the size is changing and the cursor is not parked,
// so the draw has to count the rows above the cursor at the width the
// terminal has now. By the time it gets there the terminal may have another
// width, all the more on a busy computer. A caller that can wait does so
// until Settle. With no rows, or on a terminal that does not reflow, there is
// nothing to count.
func (r *Region) Unsure() bool {
	return r.resizing && !r.parked && !r.last && !r.noReflow && len(r.rows) > 0
}

// Resizing reports whether a Resize has not been followed by Settle.
// Callers do not draw while it does, unless they must. A draw that
// finds the terminal at a new size (Size) counts as a Resize, so a
// caller looks at Resizing after it draws, and calls Settle later if it
// is set.
func (r *Region) Resizing() bool { return r.resizing }

// Settle tells the region that the terminal's size has stopped
// changing: the next draw puts the cursor where the caller wants it.
// It reports false, and changes nothing else, if the terminal has yet
// another size by now (Size): the caller waits again.
func (r *Region) Settle() bool {
	if r.resizing && r.sync() {
		return false
	}
	r.resizing = false
	return true
}

// SettleNow is Settle for a caller that cannot wait, as it is about to
// end the region (Done, or Clear for the last time): it takes the size
// the terminal has now, and the draws that follow put the cursor where
// the caller wants it whatever the terminal's size does.
func (r *Region) SettleNow() {
	if r.sync() && !r.parked {
		r.moved = true
	}
	r.resizing, r.last = false, true
}

// wrapped counts the screen rows the region takes after a terminal
// cols wide has wrapped the rows as drawn, and how many of them are
// above the cursor's.
func (r *Region) wrapped(cols int) (total, up int) {
	total, up, _, _ = r.wrappedAt(cols, r.at, r.cx, 0)
	return total, up
}

// wrappedAt is wrapped for a cursor on cell cx of row at. It also gives the
// row and cell that screen row down of the region starts with.
func (r *Region) wrappedAt(cols, at, cx, down int) (total, up, row, cell int) {
	for i := 0; i < len(r.rows); {
		// One line as the terminal sees it: rows i to j-1.
		j := i + 1
		for j < len(r.rows) && r.joined[j-1] {
			j++
		}
		line := strings.Join(r.rows[i:j], "")
		if j == i+1 && ansi.Width(line, r.model) > r.drawn {
			// Drawn with autowrap off for a narrower terminal than
			// the caller cut it for: the terminal has only the part
			// that fitted.
			line = ansi.Truncate(line, r.drawn, "", r.model)
		}
		parts := ansi.Rows(line, cols, r.model)
		n := max(1, len(parts))
		if down >= total && down < total+n {
			row = i
			for _, p := range parts[:down-total] {
				cell += ansi.Width(p, r.model)
			}
			for row+1 < j && cell >= ansi.Width(r.rows[row], r.model) {
				cell -= ansi.Width(r.rows[row], r.model)
				row++
			}
		}
		if at >= i && at < j {
			// The cursor's line: the part that holds the cursor's
			// cell. A cursor after the text stays on the text's last
			// row, also when that row is full: so tmux, kitty, foot
			// and radlib's text/vt have it. A terminal that moves it
			// to the start of the next row keeps a copy of the
			// region's first row for it.
			cur := cx
			for _, row := range r.rows[i:at] {
				cur += ansi.Width(row, r.model)
			}
			k, cells := 0, 0
			for k < len(parts)-1 {
				if cells += ansi.Width(parts[k], r.model); cur < cells {
					break
				}
				k++
			}
			up = total + k
		}
		total += n
		i = j
	}
	return total, up, row, cell
}

// growth is how many cells wider than its last answer the terminal may be
// by the next write, before two answers have given the same width.
const growth = 16

// Parked reports whether the cursor is on the region's first cell, hidden:
// a Live caller may then draw while the size changes.
func (r *Region) Parked() bool { return r.parked }

// Asking reports whether an answer to Probe is due.
func (r *Region) Asking() bool { return r.asking }

// Probe starts to park the cursor, for a Live caller after a Resize: it
// hides the cursor and asks the terminal for its size. It does nothing when
// the cursor is parked or on its way, and parks it at once on a terminal
// that leaves the rows where they are.
func (r *Region) Probe() error {
	if !r.Live || !r.resizing || r.parked || r.asking || len(r.rows) == 0 {
		return nil
	}
	if r.noReflow {
		if r.height > 0 && r.at > r.height-1 {
			return nil
		}
		var b strings.Builder
		r.hide(&b)
		b.WriteByte('\r')
		csi(&b, r.at, 'A')
		r.park()
		r.look()
		_, err := io.WriteString(r.w, b.String())
		return err
	}
	r.look()
	r.width = 0
	return r.ask(false, 0)
}

func (r *Region) hide(b *strings.Builder) {
	if !r.hid && !r.Hidden {
		b.WriteString("\x1b[?25l")
	}
	r.hid = true
}

func (r *Region) park() {
	r.parked, r.moved, r.asking, r.over = true, false, false, false
	r.at, r.cx, r.up = 0, 0, 0
}

// ask writes the question for the size and, with moving, a move to the start
// of the screen row rows above (below if negative).
func (r *Region) ask(moving bool, rows int) error {
	var b strings.Builder
	r.hide(&b)
	b.WriteString("\x1b[18t")
	if moving {
		b.WriteByte('\r')
		csi(&b, rows, 'A')
		// Line feeds, as a window that became lower may have cut off the
		// rows below a cursor that was above the region.
		b.WriteString(strings.Repeat("\n", max(-rows, 0)))
	}
	r.asking, r.moving, r.steps = true, moving, rows
	r.moved = true // the next draw works out where the top is
	r.from, r.fromX = r.at, r.cx
	if r.Asked != nil {
		r.Asked()
	}
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Answer takes the terminal's answer to the last question: the size it had
// when it read it. The cursor is then parked, or on its way with another
// question, or stays where it is, as the region's top is above the window,
// until the next Resize.
func (r *Region) Answer(cols, height int) error {
	if !r.asking || cols < 1 {
		return nil
	}
	r.asking = false
	r.lo, r.hi = min(r.lo, cols), max(r.hi, cols)
	if r.over {
		// Down again as many rows as it was above the region, unless the
		// output there has been wrapped to other rows since.
		if down := short(-r.steps, r.width, cols); down > 0 {
			r.width = cols
			return r.ask(true, -down)
		}
		r.park()
		return nil
	}
	_, up, _, _ := r.wrappedAt(cols, r.from, r.fromX, 0)
	if r.moving {
		switch left := up - r.steps; {
		case left == 0:
			r.park()
			return nil
		case left < 0:
			// The window got much wider just then, and the cursor is
			// above the region.
			r.at, r.cx, r.over, r.width = 0, 0, true, cols
			return r.ask(true, left)
		default:
			_, _, r.at, r.cx = r.wrappedAt(cols, 0, 0, left)
			up = left
		}
	}
	if height > 0 && up > height-1 {
		return nil
	}
	_, wide, _, _ := r.wrappedAt(cols+growth, r.at, r.cx, 0)
	exact := wide == 0 && cols == r.width
	if exact && r.Size != nil {
		// The terminal may have told its next size already.
		now, _, ok := r.Size()
		exact = !ok || now == cols
	}
	if !exact {
		up = min(up, wide)
	}
	r.width = cols
	return r.ask(true, up)
}

// short returns how many rows more than k the cursor can be above the
// region's top in a window that is cols wide, if it was k rows above it at a
// width of was. What the output there holds is not known, so it is as many as
// can be: better a copy of the region's top than output that is erased. In a
// narrower window each row can have become a few. In a wider one the start
// of a row can have moved to the end of the row above.
func short(k, was, cols int) int {
	switch {
	case k == 0 || cols == was:
		return 0
	case cols > was:
		return 1
	}
	return k * ((was+cols-1)/cols - 1)
}

// unanswered returns how far to go up to the region's top, or down if it is
// less than 0, for a draw that does not wait for the answer about the last
// move. The terminal made that move at one of the widths it has had in this
// resize. It goes to the lowest of the places where the top can be, as
// output above it must not be erased.
func (r *Region) unanswered() (up int) {
	up = len(r.rows) * max(r.hi, 1)
	for w := max(r.lo, 1); w <= r.hi; w++ {
		left := 0
		if r.over {
			left = -short(-r.steps, r.width, w)
		} else {
			_, left, _, _ = r.wrappedAt(w, r.from, r.fromX, 0)
			left -= r.steps
		}
		if left < 0 {
			left -= short(-left, w, r.cols)
		} else {
			_, _, at, cx := r.wrappedAt(w, 0, 0, left)
			_, left, _, _ = r.wrappedAt(r.cols, at, cx, 0)
		}
		up = min(up, left)
	}
	return up
}

// StopLive ends Live for a terminal that does not answer: the next draw is
// the one after Settle.
func (r *Region) StopLive() { r.Live = false }

// back puts a cursor that Probe has hidden back on its text, where the rows
// stay as they are.
func (r *Region) back() error {
	if !r.hid || r.resizing || r.asking && r.moving {
		return nil
	}
	var b strings.Builder
	_, from := r.wrapped(r.cols)
	_, to, _, _ := r.wrappedAt(r.cols, r.crow, r.ccol, 0)
	_, _, row, cell := r.wrappedAt(r.cols, 0, 0, to)
	x := r.ccol - cell
	for _, s := range r.rows[row:r.crow] {
		x += ansi.Width(s, r.model)
	}
	b.WriteByte('\r')
	csi(&b, to-from, 'B')
	csi(&b, from-to, 'A')
	csi(&b, min(x, r.cols-1), 'C')
	r.unpark(&b)
	r.at, r.cx, r.asking = r.crow, r.ccol, false
	_, err := io.WriteString(r.w, b.String())
	return err
}
