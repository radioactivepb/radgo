//go:build unix

package wayland

// Bindings for text-input-unstable-v3 (input methods such as IBus and
// Fcitx talk to applications through it).

// Text input content purposes and hints (a subset), with the values of
// the protocol's content_hint and content_purpose enums.
const (
	ContentPurposeNormal   = 0
	ContentPurposePassword = 8
	ContentPurposeTerminal = 13
	ContentHintNone        = 0
	ContentHintHidden      = 0x40 // hidden_text
	ContentHintSensitive   = 0x80 // sensitive_data
	ContentHintMultiline   = 0x200
)

// TextInputManager is zwp_text_input_manager_v3.
type TextInputManager struct{ Proxy }

// Dispatch decodes event op for the TextInputManager (Object).
func (*TextInputManager) Dispatch(uint16, *Decoder) error { return nil }

// GetTextInput creates the text input object of a seat.
func (m *TextInputManager) GetTextInput(seat *Seat) (*TextInput, error) {
	t := &TextInput{}
	m.NewChild(&t.Proxy, t)
	return t, m.Send(1, func(e *Encoder) { e.Uint(t.id); e.Uint(seat.id) })
}

// TextInputState is what one done event applies, in order: delete
// around the cursor, insert Commit, then show Preedit.
type TextInputState struct {
	Preedit                   string
	CursorBegin, CursorEnd    int32 // byte offsets in Preedit; -1 hides the cursor
	Commit                    string
	DeleteBefore, DeleteAfter uint32 // bytes around the cursor
	Serial                    uint32
}

// TextInput is zwp_text_input_v3.
type TextInput struct {
	Proxy
	OnEnter func(surface uint32)
	OnLeave func(surface uint32)
	// OnDone delivers the accumulated state of one atomic update.
	OnDone func(st TextInputState)

	pending TextInputState
	commits uint32
}

// Dispatch decodes event op for the TextInput (Object).
func (t *TextInput) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		if s := m.Uint(); t.OnEnter != nil {
			t.OnEnter(s)
		}
	case 1:
		if s := m.Uint(); t.OnLeave != nil {
			t.OnLeave(s)
		}
	case 2:
		t.pending.Preedit = m.String()
		t.pending.CursorBegin, t.pending.CursorEnd = m.Int(), m.Int()
	case 3:
		t.pending.Commit = m.String()
	case 4:
		t.pending.DeleteBefore, t.pending.DeleteAfter = m.Uint(), m.Uint()
	case 5:
		st := t.pending
		st.Serial = m.Uint()
		t.pending = TextInputState{}
		if t.OnDone != nil {
			t.OnDone(st)
		}
	}
	return nil
}

// Commits returns how many Commit requests were sent; compare it with a
// done event's serial to see whether the event answers the latest state.
func (t *TextInput) Commits() uint32 { return t.commits }

// Destroy destroys the object.
func (t *TextInput) Destroy() error { return t.destroy(0) }

// Enable asks for input method support (takes effect on Commit).
func (t *TextInput) Enable() error { return t.Send(1, nil) }

// Disable turns it off (takes effect on Commit).
func (t *TextInput) Disable() error { return t.Send(2, nil) }

// SetSurroundingText describes the text around the cursor: cursor and
// anchor are byte offsets into text, which must be under 4000 bytes.
func (t *TextInput) SetSurroundingText(text string, cursor, anchor int32) error {
	return t.Send(3, func(e *Encoder) { e.String(text); e.Int(cursor); e.Int(anchor) })
}

// SetTextChangeCause says whether the last change came from the input
// method (0) or elsewhere (1).
func (t *TextInput) SetTextChangeCause(cause uint32) error {
	return t.Send(4, func(e *Encoder) { e.Uint(cause) })
}

// SetContentType describes the field.
func (t *TextInput) SetContentType(hint, purpose uint32) error {
	return t.Send(5, func(e *Encoder) { e.Uint(hint); e.Uint(purpose) })
}

// SetCursorRectangle places the candidate window, in surface coordinates.
func (t *TextInput) SetCursorRectangle(x, y, w, h int32) error {
	return t.Send(6, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// Commit applies the requests sent since the last Commit.
func (t *TextInput) Commit() error {
	t.commits++
	return t.Send(7, nil)
}
