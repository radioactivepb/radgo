package a11y

import "time"

// What VoiceOver is asked to say of a text field whose description changes
// with what is typed, such as a palette's first match. It is the
// platform-independent part of nsax_darwin.go, kept without a build tag so
// that it is tested on every platform.

const (
	// newsPause is how long the typing has to pause before a description is
	// said: VoiceOver drops it for the next letter.
	newsPause = 400 * time.Millisecond
	// newsHeard is how long after a description was said it is taken to have
	// been heard. Typing before that has it said again.
	newsHeard = 3 * time.Second
)

// fieldNews decides when the description of the text field that has the
// keyboard is said. An adapter tells it of every tree (update), and calls say
// once the time that due gives has come.
type fieldNews struct {
	win        uint32
	id         uint64
	text, desc string
	at         time.Time // when desc is to be said, or zero
	said       time.Time // when it was, or zero
}

// saysNews reports whether changes of n's description are for fieldNews. A
// terminal's output is termSpeech's.
func saysNews(n *Node) bool {
	return n != nil && n.Text != nil && (n.Role == RoleTextField || n.Role == RoleTextArea)
}

// update takes note that window win shows t at now.
func (f *fieldNews) update(win uint32, t *Tree, now time.Time) {
	n := t.Nodes[t.Focus]
	if !activeWindow(t) || !saysNews(n) {
		f.drop(win)
		return
	}
	if f.win != win || f.id != n.ID {
		// VoiceOver reads the field that it comes to.
		*f = fieldNews{win: win, id: n.ID, text: n.Text.Value, desc: n.Description}
		return
	}
	typed := n.Text.Value != f.text
	f.text = n.Text.Value
	switch {
	case n.Description != f.desc:
		f.desc, f.at, f.said = n.Description, now.Add(newsPause), time.Time{}
		if f.desc == "" {
			f.at = time.Time{}
		}
	case typed && (!f.at.IsZero() || !f.said.IsZero() && now.Sub(f.said) < newsHeard):
		f.at = now.Add(newsPause)
	}
}

// drop forgets window win.
func (f *fieldNews) drop(win uint32) {
	if f.win == win {
		*f = fieldNews{}
	}
}

// due returns when say has something to say, and whether it will.
func (f *fieldNews) due() (time.Time, bool) { return f.at, !f.at.IsZero() }

// say returns what is to be said at now, or "".
func (f *fieldNews) say(now time.Time) string {
	if f.at.IsZero() || now.Before(f.at) {
		return ""
	}
	f.at, f.said = time.Time{}, now
	return f.desc
}
