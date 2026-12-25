package notify

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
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
		{name: "denied while the question is open", status: unDenied, fails: true, missing: true},
		{name: "refused without asking", status: unNotDetermined, reply: &reply{err: notAllowed}, fails: true, permission: true, missing: true, text: notAllowed.text},
		{name: "not granted", status: unNotDetermined, reply: &reply{}, fails: true, permission: true, missing: true},
		{name: "granted, status not caught up", status: unNotDetermined, reply: &reply{granted: true}, added: true},
		{name: "question not answered", status: unNotDetermined, fails: true, missing: true},
		{name: "adding refused", status: authorized, addErr: notAllowed, added: true, fails: true, permission: true, missing: true, text: notAllowed.text},
		{name: "adding fails", status: authorized, addErr: other, added: true, fails: true, text: "Invalid attachment (UNErrorDomain 100)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPermission("/Applications/Example.app")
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
	p := newPermission("/Applications/Example.app")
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
			p := newPermission("/Applications/Example.app")
			p.grace = time.Minute
			if err := p.send(ctx, f, add); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// TestMacTempFolder: the error for an app that macOS refuses because of
// where it is says so.
func TestMacTempFolder(t *testing.T) {
	for path, temp := range map[string]bool{
		"/tmp/x/Example.app":                                       true,
		"/private/tmp/Example.app":                                 true,
		"/var/folders/ab/cd/T/Test1/001/Example.app":               true,
		"/private/var/folders/ab/cd/T/Example.app":                 true,
		"/private/var/folders/ab/cd/T/AppTranslocation/E/d/Ex.app": false,
		"/Applications/Example.app":                                false,
		"/Users/me/tmp/Example.app":                                false,
	} {
		p := newPermission(path)
		p.answer(false, &nsError{"UNErrorDomain", 1, "Not allowed"})
		err := p.check(context.Background(), unNotDetermined)
		if !errors.Is(err, fs.ErrPermission) || !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "Not allowed") {
			t.Errorf("%s: %v", path, err)
		}
		if got := strings.Contains(err.Error(), "temporary folder"); got != temp {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestMacEvents(t *testing.T) {
	closed := Event{ID: "a", Closed: true, Reason: ClosedDismissed}
	for _, tc := range []struct {
		action string
		want   []Event
	}{
		{"com.apple.UNNotificationDefaultActionIdentifier", []Event{{ID: "a", Action: DefaultAction}, closed}},
		{"open", []Event{{ID: "a", Action: "open"}, closed}},
		{"com.apple.UNNotificationDismissActionIdentifier", []Event{closed}},
	} {
		if got := macEvents("a", tc.action); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.action, got, tc.want)
		}
	}
}

func TestMacButtons(t *testing.T) {
	if b := macButtonsOf([]Action{{ID: DefaultAction, Label: "Show"}, {Label: "no ID"}}); b.category != "" || b.actions != nil {
		t.Errorf("buttons for the body's click: %+v", b)
	}
	b := macButtonsOf([]Action{{ID: "open", Label: "Open"}, {ID: DefaultAction}, {ID: "later"}, {ID: "open", Label: "Again"}})
	if want := []Action{{"open", "Open"}, {"later", "later"}}; !slices.Equal(b.actions, want) {
		t.Errorf("actions %+v, want %+v", b.actions, want)
	}
	same := macButtonsOf([]Action{{"open", "Open"}, {"later", "later"}})
	if b.category == "" || same.category != b.category {
		t.Errorf("the same buttons have categories %q and %q", b.category, same.category)
	}
	for _, other := range [][]Action{
		{{"open", "Open"}},
		{{"later", "later"}, {"open", "Open"}},
		{{"open", "Open it"}, {"later", "later"}},
	} {
		if o := macButtonsOf(other); o.category == b.category {
			t.Errorf("%v has the category of %v", other, b.actions)
		}
	}
}

func TestMacCategoryList(t *testing.T) {
	l := categoryList{busy: make(chan struct{}, 1)}
	id := func(i int) string { return macCategoryPrefix + strconv.Itoa(i) }
	l.use(id(0))
	for i := range maxMacCategories {
		l.use(id(0)) // stays in use
		l.use(id(i + 1))
	}
	if len(l.ids) != maxMacCategories {
		t.Errorf("%d sets kept", len(l.ids))
	}
	if !l.keep(id(0)) || l.keep(id(1)) || !l.keep(id(maxMacCategories)) {
		t.Errorf("the wrong sets were dropped: %v", l.ids)
	}
	if !l.keep("the program's own") || l.keep(macCategoryPrefix+"of an earlier run") {
		t.Error("keep: another's category goes, or an old one stays")
	}
	if err := l.lock(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.lock(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting for a stuck macOS: %v", err)
	}
	l.unlock()
}
