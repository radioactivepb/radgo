package vt

import (
	"bytes"
	"unicode/utf8"
)

// TraceKind is what a Trace is about.
//
// Experimental: new in 0.7.
type TraceKind uint8

const (
	TraceText    TraceKind = iota // characters
	TraceControl                  // one control character, such as LF or BEL
	TraceESC                      // an escape sequence that is none of those below
	TraceCSI                      // ESC [
	TraceOSC                      // ESC ]
	TraceDCS                      // ESC P
	TraceAPC                      // ESC _
	TraceString                   // ESC X (SOS) or ESC ^ (PM), which mean nothing here
)

// String returns the kind's usual name: "text", "control", "ESC", "CSI" and
// so on.
func (k TraceKind) String() string {
	names := [...]string{"text", "control", "ESC", "CSI", "OSC", "DCS", "APC", "string"}
	if int(k) < len(names) {
		return names[k]
	}
	return "unknown"
}

// maxTraceRaw is how much of a sequence a Trace has.
const maxTraceRaw = 512

// Trace is one piece of a program's output: a run of characters, a control
// character or a whole sequence. See Screen.SetTracer.
//
// Experimental: new in 0.7.
type Trace struct {
	Kind TraceKind
	// Raw is the piece as it came, with what starts and ends it. Of a
	// sequence longer than 512 bytes it has the first 512; text comes in
	// pieces that are short enough. It is valid during the call only.
	Raw []byte
	// Size is how many bytes there were.
	Size int
	// Handled is false if the screen does not know the sequence or has
	// dropped it: for its length, because another sequence or CAN came
	// before its end, or as its arguments make no sense. A sequence that
	// changes nothing at the moment is handled, and so is one that the
	// screen has answered with an error. One with several codes (modes,
	// colours and styles) is handled if the screen knows any of them, unless
	// there are more than 32 of them.
	Handled bool
}

// SetTracer has f called with each piece of the output once the screen has
// carried it out, in order: for a view that shows what a program sends and
// what of it the terminal does not know. nil turns it off, and then it costs
// nothing.
//
// Text comes in runs, which can end anywhere between two characters. A
// sequence that is cut by the end of a Write comes once it is whole; one
// that has begun before SetTracer does not come. A control character inside
// a sequence takes effect at once, so it comes before the sequence and is not
// in its Raw. A picture that the screen waits for (Options.OnResume) comes
// when it is shown.
//
// f runs inside Write or Resume. It may read the Screen, but must not call
// what changes it.
//
// Experimental: new in 0.7.
func (s *Screen) SetTracer(f func(Trace)) {
	ps := s.parser
	switch {
	case ps.tr != nil:
		ps.tr.f = f // the output may be under way, in f itself
	case f != nil:
		ps.tr = &tracing{f: f, skip: ps.state != stGround || ps.utf8len > 0}
	}
}

// tracing is what the parser keeps for a tracer.
type tracing struct {
	f    func(Trace)
	raw  []byte // the first bytes of the text or the sequence under way
	size int    // and how many there are
	skip bool   // until the sequence that has begun already ends
	// wait is the picture that the screen waits for, valid if waits.
	wait  Trace
	waits bool
}

func (t *tracing) add(b ...byte) {
	t.raw = append(t.raw, b[:min(len(b), maxTraceRaw-len(t.raw))]...)
	t.size += len(b)
}

// traceEnd reports what has been collected, or leaves it for traceResumed.
func (ps *parser) traceEnd(kind TraceKind, handled bool) {
	t := ps.tr
	tr := Trace{Kind: kind, Raw: t.raw, Size: t.size, Handled: handled}
	t.raw, t.size = t.raw[:0], 0
	switch {
	case ps.stop:
		tr.Raw = bytes.Clone(tr.Raw)
		t.wait, t.waits = tr, true
	case tr.Size > 0 && t.f != nil:
		t.f(tr)
	}
}

// traceText reports the text collected, but for a character that is not
// whole yet.
func (ps *parser) traceText() {
	t := ps.tr
	part := ps.utf8buf[:0]
	if ps.utf8len > 0 {
		part = ps.utf8buf[:ps.utf8n]
		t.size -= len(part)
		t.raw = t.raw[:t.size]
	}
	ps.traceEnd(TraceText, true)
	t.add(part...)
}

// traceResumed reports the picture that was waited for. ok is false if it was
// given up.
func (ps *parser) traceResumed(ok bool) {
	t := ps.tr
	if t == nil || !t.waits {
		return
	}
	tr := t.wait
	t.wait, t.waits = Trace{}, false
	tr.Handled = tr.Handled && ok && !ps.unknown
	if t.f != nil {
		t.f(tr)
	}
}

// kind is the kind of the sequence collected.
func (t *tracing) kind() TraceKind {
	if len(t.raw) > 1 {
		switch t.raw[1] {
		case '[':
			return TraceCSI
		case ']':
			return TraceOSC
		case 'P':
			return TraceDCS
		case '_':
			return TraceAPC
		case 'X', '^':
			return TraceString
		}
	}
	return TraceESC
}

// writeTraced is write with a tracer.
func (ps *parser) writeTraced(data []byte) int {
	t := ps.tr
	if t.f == nil { // turned off
		ps.tr = nil
		return ps.write(data)
	}
	for i := 0; i < len(data); i++ {
		b := data[i]
		if t.skip {
			ps.step(b)
			t.skip = ps.state != stGround || ps.utf8len > 0
			if ps.stop {
				ps.stop = false
				return i + 1
			}
			continue
		}
		if ps.utf8len > 0 && b&0xc0 != 0x80 {
			// A broken character. As in step, but the text ends here.
			ps.utf8len, ps.utf8n = 0, 0
			ps.h.print(utf8.RuneError)
		}
		if ps.state == stGround {
			if b >= 0x20 && b != 0x7f {
				if ps.utf8len == 0 && len(t.raw) > maxTraceRaw-utf8.UTFMax {
					ps.traceText()
				}
				j := i + 1
				if b < 0x7f && asciiFastPath {
					for most := i + maxTraceRaw - len(t.raw); j < min(len(data), most) && data[j] >= 0x20 && data[j] < 0x7f; {
						j++
					}
				}
				t.add(data[i:j]...)
				if b < 0x7f && asciiFastPath {
					ps.h.printASCII(data[i:j])
				} else {
					ps.step(b)
				}
				i = j - 1
				continue
			}
			ps.traceText()
			if b != 0x1b {
				ps.traceControl(b)
				continue
			}
			t.add(b)
			ps.step(b)
			continue
		}
		if st := ps.state; st >= stOSC {
			if ps.strEsc && b != '\\' {
				// The string ends without its end, before that ESC.
				t.size--
				t.raw = t.raw[:min(len(t.raw), t.size)]
				ps.traceEnd(t.kind(), false)
				ps.state = stGround
				ps.release()
				ps.enterEscape()
				t.add(0x1b)
				i--
				continue
			}
			if (st == stDCS || st == stAPC) && !ps.strEsc {
				j := i
				for j < len(data) && data[j] >= 0x20 && data[j] != 0x7f {
					j++
				}
				if j > i {
					t.add(data[i:j]...)
					ps.addStr(data[i:j])
					i = j - 1
					continue
				}
			}
			if b == 0x18 || b == 0x1a {
				ps.traceCut(b)
				continue
			}
			ps.unknown = false
			t.add(b)
			ps.step(b)
			if ps.state == stGround {
				dropped := st == stOSC && ps.oscOver || (st == stDCS || st == stAPC) && ps.strOver
				ps.traceEnd(t.kind(), st != stString && !dropped && !ps.unknown)
				if ps.stop {
					ps.stop = false
					return i + 1
				}
			}
			continue
		}
		switch st := ps.state; {
		case b == 0x18 || b == 0x1a:
			ps.traceCut(b)
		case b == 0x1b:
			ps.traceEnd(t.kind(), false)
			t.add(b)
			ps.step(b)
		case b < 0x20 || b == 0x7f:
			raw, size := bytes.Clone(t.raw), t.size
			t.raw, t.size = t.raw[:0], 0
			ps.traceControl(b)
			t.raw, t.size = append(t.raw, raw...), size
		default:
			ps.unknown = false
			t.add(b)
			ps.step(b)
			if ps.state == stGround {
				ps.traceEnd(t.kind(), st != stCSIIgnore && !(st == stEscapeInter && ps.escOver) && !(st == stCSI && ps.p.over) && !ps.unknown)
			}
		}
	}
	if ps.state == stGround && !t.skip {
		ps.traceText()
	}
	return len(data)
}

// traceControl carries out a control character and reports it.
func (ps *parser) traceControl(b byte) {
	ps.unknown = false
	ps.step(b)
	ps.tr.add(b)
	ps.traceEnd(TraceControl, !ps.unknown)
}

// traceCut is CAN or SUB inside a sequence.
func (ps *parser) traceCut(b byte) {
	ps.traceEnd(ps.tr.kind(), false)
	ps.traceControl(b)
}

// unknown notes for the tracer that the screen has done nothing with the
// sequence it was given: it does not know it, or its arguments make no sense.
func (s *Screen) unknown() { s.parser.unknown = true }
