package notify

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"
)

// answered returns a channel a completion handler has already answered.
func answered[T any](v T) <-chan T {
	ch := make(chan T, 1)
	ch <- v
	return ch
}

// TestMacSend: what Send on macOS makes of the authorization status, the
// reply to the permission request and the answer to adding (#447).
func TestMacSend(t *testing.T) {
	const authorized, provisional = 2, 3
	notAllowed := &nsError{"UNErrorDomain", 1, "Notifications are not allowed for this application"}
	other := &nsError{"UNErrorDomain", 100, "Invalid attachment"}
	type reply struct {
		granted bool
		err     *nsError
	}
	for _, c := range []struct {
		name       string
		status     int
		reply      *reply // nil: the request is not answered
		addErr     *nsError
		added      bool
		fails      bool
		permission bool // the error matches fs.ErrPermission
		missing    bool // and ErrUnavailable
		text       string
	}{
		{name: "allowed", status: authorized, reply: &reply{granted: true}, added: true},
		{name: "provisional", status: provisional, added: true},
		{name: "allowed in Settings after a refusal", status: authorized, reply: &reply{err: notAllowed}, added: true},
		{name: "turned off", status: unDenied, reply: &reply{}, fails: true, permission: true, missing: true},
		{name: "turned off, no reply yet", status: unDenied, fails: true, permission: true, missing: true},
		{name: "refused without asking", status: unNotDetermined, reply: &reply{err: notAllowed}, fails: true, permission: true, missing: true, text: notAllowed.text},
		{name: "not granted", status: unNotDetermined, reply: &reply{}, fails: true, permission: true, missing: true},
		{name: "granted, status not caught up", status: unNotDetermined, reply: &reply{granted: true}, added: true},
		{name: "question not answered", status: unNotDetermined, fails: true, missing: true},
		{name: "adding refused", status: authorized, addErr: notAllowed, added: true, fails: true, permission: true, missing: true, text: notAllowed.text},
		{name: "adding fails", status: authorized, addErr: other, added: true, fails: true, text: "Invalid attachment (UNErrorDomain 100)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPermission()
			p.grace = 10 * time.Millisecond
			if c.reply != nil {
				p.answer(c.reply.granted, c.reply.err)
			}
			added := false
			err := p.send(context.Background(),
				func() (<-chan int, error) { return answered(c.status), nil },
				func() (<-chan *nsError, error) { added = true; return answered(c.addErr), nil })
			if added != c.added || (err != nil) != c.fails {
				t.Fatalf("added %v, error %v", added, err)
			}
			if errors.Is(err, fs.ErrPermission) != c.permission || errors.Is(err, ErrUnavailable) != c.missing {
				t.Errorf("error %v: ErrPermission %v, ErrUnavailable %v", err, errors.Is(err, fs.ErrPermission), errors.Is(err, ErrUnavailable))
			}
			if c.text != "" && !strings.Contains(err.Error(), c.text) {
				t.Errorf("error %q lacks %q", err, c.text)
			}
		})
	}
}

// TestMacSendReplyInGrace: a refusal still on its way when Send comes
// right after New is waited for.
func TestMacSendReplyInGrace(t *testing.T) {
	p := newPermission()
	p.grace = time.Minute
	time.AfterFunc(10*time.Millisecond, func() { p.answer(false, nil) })
	if err := p.check(context.Background(), unNotDetermined); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("got %v", err)
	}
}

// TestMacSendBounded: ctx ends each wait, whatever macOS leaves
// unanswered.
func TestMacSendBounded(t *testing.T) {
	status := func() (<-chan int, error) { return answered(unNotDetermined), nil }
	silent := func() (<-chan int, error) { return nil, nil }
	allowed := func() (<-chan int, error) { return answered(2), nil }
	add := func() (<-chan *nsError, error) { return nil, nil }
	for name, f := range map[string]func() (<-chan int, error){"status": silent, "question": status, "add": allowed} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			p := newPermission()
			p.grace = time.Minute
			if err := p.send(ctx, f, add); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
