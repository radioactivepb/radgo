package notify

import (
	"context"
	"fmt"
	"io/fs"
	"time"
)

// What the UserNotifications route of macOS makes of the system's
// answers. It makes no macOS calls, so it is tested on every system;
// darwin.go gets the answers.

// Values of UNAuthorizationStatus. The others (authorized, provisional,
// ephemeral) let notifications be shown.
const (
	unNotDetermined = 0
	unDenied        = 1
)

// permissionGrace is how long after New asked for permission Send still
// waits for macOS's reply. A refusal comes at once; a question put to
// the user is answered when they click, which may be never.
const permissionGrace = 2 * time.Second

// nsError is what an NSError said.
type nsError struct {
	domain string
	code   int
	text   string
}

// macRefusal is macOS not letting the program notify. It matches
// ErrUnavailable, and fs.ErrPermission when macOS has said no.
type macRefusal struct {
	why       string
	forbidden bool
}

func (r *macRefusal) Error() string { return "notify: " + r.why }

func (r *macRefusal) Is(target error) bool {
	return target == ErrUnavailable || r.forbidden && target == fs.ErrPermission
}

// refused is macOS saying no; e, which may be nil, is its reason.
func refused(e *nsError) error {
	why := "macOS does not allow this program's notifications"
	if e != nil {
		why += " (" + e.text + ")"
	}
	return &macRefusal{why: why, forbidden: true}
}

// macError is the error for an NSError from UserNotifications.
func macError(e *nsError) error {
	// UNErrorCodeNotificationsNotAllowed
	if e.domain == "UNErrorDomain" && e.code == 1 {
		return refused(e)
	}
	return fmt.Errorf("notify: macOS: %s (%s %d)", e.text, e.domain, e.code)
}

// permission is the reply to requestAuthorization, which comes late or
// never when macOS asks the user.
type permission struct {
	asked time.Time
	grace time.Duration
	done  chan struct{} // closed by answer
	// set before done is closed
	granted bool
	err     *nsError
}

func newPermission() *permission {
	return &permission{asked: time.Now(), grace: permissionGrace, done: make(chan struct{})}
}

// answer records macOS's reply. It is called at most once.
func (p *permission) answer(granted bool, err *nsError) {
	p.granted, p.err = granted, err
	close(p.done)
}

// check says whether a notification may be handed to macOS, whose
// authorization status for the program is now status. The status is what
// counts: the user may change it at any time in System Settings. The
// reply to the request only tells a status that is still undetermined
// apart: refused without a question, or not answered.
func (p *permission) check(ctx context.Context, status int) error {
	switch status {
	case unDenied:
		var e *nsError
		select {
		case <-p.done:
			e = p.err
		default:
		}
		return refused(e)
	case unNotDetermined:
		t := time.NewTimer(time.Until(p.asked.Add(p.grace)))
		defer t.Stop()
		select {
		case <-p.done:
		case <-t.C:
		case <-ctx.Done():
		}
		select {
		case <-p.done:
		default:
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("notify: %w", err)
			}
			return &macRefusal{why: "macOS has not said yet whether this program may notify (its question to the user may still be open)"}
		}
		if p.err != nil {
			return macError(p.err)
		}
		if !p.granted {
			return refused(nil)
		}
	}
	return nil
}

// send hands one notification to macOS and returns what macOS made of
// it. status asks for the authorization status and add adds the request;
// both return the channel their completion handler answers on.
func (p *permission) send(ctx context.Context, status func() (<-chan int, error), add func() (<-chan *nsError, error)) error {
	sc, err := status()
	if err != nil {
		return err
	}
	st, err := await(ctx, sc)
	if err != nil {
		return err
	}
	if err := p.check(ctx, st); err != nil {
		return err
	}
	ac, err := add()
	if err != nil {
		return err
	}
	e, err := await(ctx, ac)
	if err != nil {
		return err
	}
	if e != nil {
		return macError(e)
	}
	return nil
}

// await returns what arrives on ch, or ctx's error.
func await[T any](ctx context.Context, ch <-chan T) (T, error) {
	var v T
	select {
	case v = <-ch:
		return v, nil
	case <-ctx.Done():
	}
	select {
	case v = <-ch: // it came all the same
		return v, nil
	default:
		return v, fmt.Errorf("notify: %w", ctx.Err())
	}
}
