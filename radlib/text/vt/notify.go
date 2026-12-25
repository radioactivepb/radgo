package vt

import (
	"encoding/base64"
	"slices"
	"strings"
	"unicode"
)

// Desktop notifications programs ask for: OSC 9 (iTerm2), OSC 777;notify
// (rxvt-unicode) and OSC 99 (kitty). The screen collects them; the front
// end shows them.

// Notification is a desktop notification a program asked for.
type Notification struct {
	Title, Body string
	// Unfocused asks for it only when the window isn't focused (OSC 99
	// o=unfocused or o=invisible).
	Unfocused bool
}

const (
	maxNotifyText    = 1024 // bytes of a title or body
	maxNotifyPending = 16   // notifications waiting for TakeNotifications
	maxNotifyParts   = 8    // OSC 99 notifications being assembled
)

// TakeNotifications returns the notifications asked for since the last
// call.
func (s *Screen) TakeNotifications() []Notification {
	n := s.notes
	s.notes = nil
	return n
}

func (s *Screen) notify(n Notification) {
	n.Title, n.Body = cleanNotify(n.Title), cleanNotify(n.Body)
	if n.Title == "" && n.Body == "" || len(s.notes) >= maxNotifyPending {
		return
	}
	s.notes = append(s.notes, n)
}

// cleanNotify makes text safe to show: valid UTF-8, no control
// characters, bounded.
func cleanNotify(t string) string {
	if len(t) > maxNotifyText {
		t = t[:maxNotifyText]
	}
	t = strings.ToValidUTF8(t, "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(t))
}

// osc9 is OSC 9 ; body. ConEmu uses OSC 9 ; n ; ... for other things
// (progress bars and the like); those are not notifications.
func (s *Screen) osc9(p []byte) {
	if rest, ok := strings.CutPrefix(string(p), "4;"); ok {
		s.osc94([]byte(rest))
		return
	}
	i := 0
	for i < len(p) && p[i] >= '0' && p[i] <= '9' {
		i++
	}
	if i > 0 && (i == len(p) || p[i] == ';') {
		s.unknown()
		return
	}
	s.notify(Notification{Body: string(p)})
}

// osc777 is OSC 777 ; notify ; title ; body.
func (s *Screen) osc777(p []byte) {
	parts := strings.SplitN(string(p), ";", 3)
	if len(parts) < 2 || parts[0] != "notify" {
		s.unknown()
		return
	}
	n := Notification{Title: parts[1]}
	if len(parts) == 3 {
		n.Body = parts[2]
	}
	s.notify(n)
}

// notifyPart is an OSC 99 notification being assembled from chunks.
type notifyPart struct {
	id        string
	n         Notification
	unfocused bool
}

// osc99 is kitty's OSC 99 ; metadata ; payload. Metadata is key=value
// pairs separated by colons: i (an id joining chunks), d (0 while more
// chunks follow), p (title or body), e (1: payload is base64), o (always,
// unfocused, invisible). p=? asks what is supported.
func (s *Screen) osc99(data []byte) {
	meta, payload, _ := strings.Cut(string(data), ";")
	id, done, part, enc, when := "", true, "title", false, ""
	for _, kv := range strings.Split(meta, ":") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "i":
			id = v
		case "d":
			done = v != "0"
		case "p":
			part = v
		case "e":
			enc = v == "1"
		case "o":
			when = v
		}
	}
	if part == "?" {
		if isNotifyID(id) {
			s.send("\x1b]99;i=", id, ":p=?;p=title,body:o=always,unfocused,invisible\x1b\\")
		}
		return
	}
	if enc {
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(payload)
		}
		if err != nil {
			s.unknown()
			return
		}
		payload = string(b)
	}
	var np *notifyPart
	if id != "" {
		for i := range s.noteParts {
			if s.noteParts[i].id == id {
				np = &s.noteParts[i]
			}
		}
	}
	if np == nil {
		if len(s.noteParts) >= maxNotifyParts {
			s.noteParts = s.noteParts[1:]
		}
		s.noteParts = append(s.noteParts, notifyPart{id: id})
		np = &s.noteParts[len(s.noteParts)-1]
	}
	switch part {
	case "title":
		if len(np.n.Title) < maxNotifyText {
			np.n.Title += payload
		}
	case "body":
		if len(np.n.Body) < maxNotifyText {
			np.n.Body += payload
		}
	default:
		// Icons, buttons and the like aren't shown; their chunks still
		// end the notification when they say so.
	}
	if when == "unfocused" || when == "invisible" {
		np.unfocused = true
	} else if when == "always" {
		np.unfocused = false
	}
	if !done {
		return
	}
	n := np.n
	n.Unfocused = np.unfocused
	for i := range s.noteParts {
		if &s.noteParts[i] == np {
			s.noteParts = slices.Delete(s.noteParts, i, i+1)
			break
		}
	}
	s.notify(n)
}

// isNotifyID reports whether id is safe to echo back: kitty allows
// letters, digits, - _ + and .
func isNotifyID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_+.", r)) {
			return false
		}
	}
	return true
}
