package vt

import (
	"bytes"
	"encoding/base64"
)

// ClipboardRequest is a program's OSC 52 request to set or read a
// selection. The front end decides whether to honour it.
type ClipboardRequest struct {
	Primary bool   // the primary selection rather than the clipboard
	Query   bool   // the program wants the contents (answer with ClipboardReply)
	Data    []byte // what to store, when not a query; empty clears

	sel  string // the selections named, for the reply
	term string
}

// SetClipboardHandler sets the function called for OSC 52 requests. It
// runs inside Write. Without a handler the requests are ignored.
func (s *Screen) SetClipboardHandler(f func(ClipboardRequest)) { s.onClipboard = f }

// ClipboardReply answers a query with the selection's contents (or with
// nothing, when reading is not allowed).
func (s *Screen) ClipboardReply(req ClipboardRequest, data []byte) {
	s.send("\x1b]52;", req.sel, ";"+base64.StdEncoding.EncodeToString(data)+req.term)
}

// oscClipboard handles "OSC 52 ; Pc ; Pd": Pc names selections (c
// clipboard, p primary, s select; empty means the clipboard), Pd is base64
// text to store, or "?" to ask for the contents.
func (s *Screen) oscClipboard(args []byte) {
	if s.onClipboard == nil {
		s.unknown()
		return
	}
	sel, data, ok := bytes.Cut(args, []byte{';'})
	if !ok {
		s.unknown()
		return
	}
	var clip, primary bool
	var known []byte // each selection xterm has a letter for, once, as xterm answers
	for _, c := range sel {
		if bytes.IndexByte([]byte("cpqs01234567"), c) >= 0 && bytes.IndexByte(known, c) < 0 {
			known = append(known, c)
		}
		switch c {
		case 'c':
			clip = true
		case 'p', 's':
			primary = true
		}
	}
	if len(sel) == 0 {
		clip = true
	}
	if !clip && !primary {
		s.unknown() // cut buffers and the like
		return
	}
	req := ClipboardRequest{sel: string(known), term: s.oscTerminator()}
	if string(data) == "?" {
		req.Query = true
		req.Primary = !clip
		s.onClipboard(req)
		return
	}
	text, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil {
		text, err = base64.RawStdEncoding.DecodeString(string(bytes.TrimRight(data, "=")))
		if err != nil {
			text = nil // xterm: anything that isn't base64 clears the selection
		}
	}
	req.Data = text
	if clip {
		s.onClipboard(req)
	}
	if primary {
		req.Primary = true
		s.onClipboard(req)
	}
}
