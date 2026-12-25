package window

import (
	"fmt"
	"testing"
)

// betweenEvent is posted among key presses.
type betweenEvent struct{}

func (betweenEvent) Target() *Window { return nil }

// checkKeyText checks what KeyEvent promises: the text of a press comes right
// behind it. want is the text of all presses, others how many events of other
// kinds have to be among them.
func checkKeyText(t *testing.T, evs []Event, want string, others int) {
	t.Helper()
	text, log, other := "", "", 0
	for i, e := range evs {
		log += fmt.Sprintf("\n\t%T%+v", e, e)
		switch e := e.(type) {
		case TextEvent:
			text += e.Text
			if i == 0 {
				t.Errorf("the text %q comes first", e.Text)
			} else if k, ok := evs[i-1].(KeyEvent); !ok || !k.Pressed || k.Window != e.Window {
				t.Errorf("the text %q comes behind %T%+v, want its key press", e.Text, evs[i-1], evs[i-1])
			}
		case KeyEvent:
		default:
			other++
		}
	}
	if text != want || other < others {
		t.Errorf("text %q and %d other events, want %q and at least %d", text, other, want, others)
	}
	if t.Failed() {
		t.Log(log)
	}
}
