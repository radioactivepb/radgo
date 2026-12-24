package instance

import (
	"context"
	"errors"
	"testing"
	"time"
)

// shortReply makes the empty reply for a silent program come at once.
func shortReply(t *testing.T) {
	old := replyTimeout
	replyTimeout = 20 * time.Millisecond
	t.Cleanup(func() { replyTimeout = old })
}

// Without RequireReply a silent instance is answered for; with it, the
// sender's time runs out, and the error is not one that says the
// instance has the message or is gone.
func TestRequireReplyHung(t *testing.T) {
	shortReply(t)
	for _, require := range []bool{false, true} {
		o := &Options{Dir: t.TempDir()}
		in, err := Lock("org.example.Hung", o)
		if err != nil {
			t.Fatal(err)
		}
		if require {
			in.RequireReply()
		}
		taken := make(chan *Message, 1)
		go func() { taken <- <-in.Messages() }()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err = Send(ctx, "org.example.Hung", o, Message{})
		cancel()
		m := <-taken
		switch {
		case !require && err != nil:
			t.Errorf("without RequireReply: %v", err)
		case require && !errors.Is(err, context.DeadlineExceeded):
			t.Errorf("with RequireReply: %v", err)
		}
		m.Reply(nil) // late, after the sender has left: harmless
		in.Close()
	}
}

// Close gives an unanswered message no answer, so the sender knows to
// try again; a Reply made before Close is still sent.
func TestRequireReplyClose(t *testing.T) {
	for _, answered := range []bool{false, true} {
		o := &Options{Dir: t.TempDir()}
		in, err := Lock("org.example.Close", o)
		if err != nil {
			t.Fatal(err)
		}
		in.RequireReply()
		go func() {
			m := <-in.Messages()
			if answered {
				m.Reply([]byte("done"))
			}
			in.Close()
		}()
		b, err := Call(t.Context(), "org.example.Close", o, Message{})
		if answered && (err != nil || string(b) != "done") {
			t.Errorf("answered: %q, %v", b, err)
		}
		if !answered && !errors.Is(err, ErrNotRunning) {
			t.Errorf("unanswered: %v", err)
		}
		in.Close()
	}
}
