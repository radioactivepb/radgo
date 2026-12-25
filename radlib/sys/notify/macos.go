package notify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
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

// inTempFolder reports whether the .app at path is in a temporary folder,
// where macOS refuses its notifications without asking the user or listing
// it in System Settings. An app that Gatekeeper runs from a copy
// (AppTranslocation) is in one too, but not by its own choice.
func inTempFolder(path string) bool {
	path = strings.TrimPrefix(path, "/private")
	return (strings.HasPrefix(path, "/tmp/") || strings.HasPrefix(path, "/var/folders/")) &&
		!strings.Contains(path, "/AppTranslocation/")
}

// permission is the reply to requestAuthorization, which comes late or
// never when macOS asks the user.
type permission struct {
	app   string // the path of the .app
	asked time.Time
	grace time.Duration
	done  chan struct{} // closed by answer
	// set before done is closed
	granted bool
	err     *nsError
}

func newPermission(app string) *permission {
	return &permission{app: app, asked: time.Now(), grace: permissionGrace, done: make(chan struct{})}
}

// answer records macOS's reply. It is called at most once.
func (p *permission) answer(granted bool, err *nsError) {
	p.granted, p.err = granted, err
	close(p.done)
}

// check says whether a notification may be handed to macOS, whose
// authorization status for the program is now status. The status is what
// counts: the user may change it at any time in System Settings. The
// reply to the request only tells the others apart: refused, or not
// answered. (A refusal is answered at once.)
func (p *permission) check(ctx context.Context, status int) error {
	if status != unDenied && status != unNotDetermined {
		return nil
	}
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
	switch {
	case status == unDenied:
		return refused(p.err)
	case p.err != nil:
		err := macError(p.err)
		if errors.Is(err, fs.ErrPermission) && inTempFolder(p.app) {
			return &macRefusal{forbidden: true, why: "macOS allows no notifications of an app in a temporary folder, as " + p.app +
				" is; move it, for example to Applications (" + p.err.text + ")"}
		}
		return err
	case !p.granted:
		return refused(nil)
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

// macTokenKey is the key in a notification's userInfo for the token of
// the Notifier that sent it. Clicks on notifications of an earlier run
// carry another token, and are not reported.
const macTokenKey = "radlib.notifier"

// newMacToken returns a token that no other Notifier has, in this run or
// an earlier one.
func newMacToken() string { return rand.Text() }

// macEvents is what the user did with the notification id, from the
// action identifier of a UNNotificationResponse. macOS takes a
// notification away once it is clicked.
func macEvents(id, action string) []Event {
	closed := Event{ID: id, Closed: true, Reason: ClosedDismissed}
	switch action {
	case "com.apple.UNNotificationDismissActionIdentifier":
		return []Event{closed}
	case "com.apple.UNNotificationDefaultActionIdentifier":
		action = DefaultAction
	}
	return []Event{{ID: id, Action: action}, closed}
}

// macButtons is a set of buttons, which macOS wants registered as a
// category before a notification can name it.
type macButtons struct {
	category string // empty for no buttons
	actions  []Action
}

const macCategoryPrefix = "radlib.buttons."

// macButtonsOf returns the buttons for a notification's actions. Equal
// sets share a category.
func macButtonsOf(actions []Action) macButtons {
	var b macButtons
	h := sha256.New()
	seen := map[string]bool{}
	for _, a := range actions {
		if a.ID == DefaultAction || a.ID == "" || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		if a.Label == "" {
			a.Label = a.ID
		}
		b.actions = append(b.actions, a)
		fmt.Fprintf(h, "%q %q\n", a.ID, a.Label)
	}
	if len(b.actions) > 0 {
		b.category = macCategoryPrefix + hex.EncodeToString(h.Sum(nil)[:12])
	}
	return b
}

// maxMacCategories bounds the sets of buttons this program leaves
// registered: macOS keeps them, and never says that a notification with
// one is gone. The oldest go first; their notifications lose the buttons.
const maxMacCategories = 64

// categoryList is the sets of buttons in use, the latest last.
type categoryList struct {
	busy chan struct{} // holds one while the center's sets are read and replaced
	ids  []string
}

var macCategories = categoryList{busy: make(chan struct{}, 1)}

// lock waits for its turn as long as ctx allows; unlock when it returns nil.
func (l *categoryList) lock(ctx context.Context) error {
	select {
	case l.busy <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("notify: %w", ctx.Err())
	}
}

func (l *categoryList) unlock() { <-l.busy }

func (l *categoryList) use(id string) {
	if i := slices.Index(l.ids, id); i >= 0 {
		l.ids = slices.Delete(l.ids, i, i+1)
	}
	l.ids = append(l.ids, id)
	if n := len(l.ids) - maxMacCategories; n > 0 {
		l.ids = slices.Delete(l.ids, 0, n)
	}
}

// keep reports whether a registered category stays: one that is in use or
// not from here.
func (l *categoryList) keep(id string) bool {
	return !strings.HasPrefix(id, macCategoryPrefix) || slices.Contains(l.ids, id)
}
