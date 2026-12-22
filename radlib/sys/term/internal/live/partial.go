package live

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// MaxPartial is the most text a Partial holds while it waits for a line
// break; more is written as a line.
const MaxPartial = 4096

// Partial holds text written above a region in pieces until its line
// break: WriteAbove ends each call with a line break, so a line written
// in two calls would show as two lines. The zero value is empty. It is
// not safe for concurrent use.
type Partial struct{ held []byte }

// MaxResizing is the most text a Partial holds while the terminal is
// being resized.
const MaxResizing = 64 << 10

// Write writes the whole lines of what is held plus p above r, and holds
// the rest. Held text longer than MaxPartial is written as a line up to
// a cut that splits no rune or escape sequence (SafeCut). After an
// error the text that failed is dropped, so the held text stays small.
//
// While the terminal is being resized (r.Resizing) whole lines are held
// too, up to MaxResizing bytes, as drawing then may go wrong: the
// caller writes them with Write(r, nil) when the size has settled.
func (h *Partial) Write(r *Region, p []byte) error {
	if r.Resizing() && len(h.held)+len(p) <= MaxResizing {
		h.held = append(h.held, p...)
		return nil
	}
	if len(p) == 0 {
		// Lines held during a resize.
		p, h.held = h.held, nil
	}
	var err error
	if i := bytes.LastIndexByte(p, '\n'); i >= 0 {
		line := append(h.held, p[:i+1]...)
		h.held = nil
		p = p[i+1:]
		err = r.WriteAbove(line)
	}
	h.held = append(h.held, p...)
	if len(h.held) > MaxPartial {
		cut := SafeCut(h.held)
		if werr := r.WriteAbove(h.held[:cut]); werr != nil {
			err = werr
		}
		h.held = append(h.held[:0], h.held[cut:]...)
	}
	if len(h.held) == 0 {
		h.held = nil
	}
	return err
}

// Take returns the held text, or nil if there is none, and empties h.
func (h *Partial) Take() []byte {
	t := h.held
	h.held = nil
	return t
}

// SafeCut is where to cut held text so that no rune or escape sequence
// is split: before an unfinished string sequence (OSC, DCS, APC, PM,
// SOS), CSI or rune at the end. A sequence longer than ansi.MaxSequence
// is not one, and is cut anyway.
func SafeCut(p []byte) int {
	cut := len(p)
	// The last string sequence start; unfinished if no BEL or ST follows.
	for k := len(p) - 2; k >= 0 && len(p)-k <= ansi.MaxSequence; k-- {
		if p[k] == 0x1b && strings.IndexByte("]P_^X", p[k+1]) >= 0 {
			if bytes.IndexByte(p[k:], 0x07) < 0 && !bytes.Contains(p[k+2:], []byte("\x1b\\")) {
				cut = k
			}
			break
		}
	}
	// A CSI or other sequence at the end: ESC dropped by Strip alone
	// means it is unfinished.
	if k := bytes.LastIndexByte(p[:cut], 0x1b); k >= 0 && cut-k <= 64 {
		tail := string(p[k:cut])
		if ansi.Strip(tail) == tail[1:] && len(tail) > 1 && strings.IndexByte("]P_^X", tail[1]) < 0 || len(tail) == 1 {
			cut = k
		}
	}
	rs := cut
	for rs > 0 && cut-rs < utf8.UTFMax && !utf8.RuneStart(p[rs-1]) {
		rs--
	}
	if rs > 0 && !utf8.FullRune(p[rs-1:cut]) {
		cut = rs - 1
	}
	if cut == 0 {
		return len(p)
	}
	return cut
}
