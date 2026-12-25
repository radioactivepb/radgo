package notify

import (
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// fakeResponse stands for a UNNotificationResponse, its notification and
// that one's request and content.
var fakeResponse struct {
	sync.Mutex
	action, id, info objc.ID
}

func fakeResponseClass() objc.ID {
	get := func(v *objc.ID) func(*ffi.CallbackArgs) {
		return func(a *ffi.CallbackArgs) {
			fakeResponse.Lock()
			defer fakeResponse.Unlock()
			a.R0 = uintptr(*v)
		}
	}
	self := func(a *ffi.CallbackArgs) { a.R0 = a.Int(0) }
	return makeClass("RadlibNotifyTestResponse", "", []classMethod{
		{"notification", "@@:", self},
		{"request", "@@:", self},
		{"content", "@@:", self},
		{"actionIdentifier", "@@:", get(&fakeResponse.action)},
		{"identifier", "@@:", get(&fakeResponse.id)},
		{"userInfo", "@@:", get(&fakeResponse.info)},
	})
}

// TestMacDelegate calls the delegate's methods as macOS does, outside an
// app bundle, where there is no notification center.
func TestMacDelegate(t *testing.T) {
	if err := objc.Load(); err != nil {
		t.Fatal(err)
	}
	if err := objc.Framework("UserNotifications"); err != nil {
		t.Fatal(err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	old := mainQueue
	mainQueue = func() uintptr { return ffi.Call(objc.Func("dispatch_get_global_queue"), 0, 0) }
	defer func() { mainQueue = old }()

	cls, fake := macDelegateClass(), fakeResponseClass()
	if cls == 0 || fake == 0 {
		t.Fatalf("classes %d %d", cls, fake)
	}
	delegate, resp := cls.Send("new"), fake.Send("new")
	defer delegate.Release()
	defer resp.Release()
	for _, sel := range []string{
		"userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:",
		"userNotificationCenter:willPresentNotification:withCompletionHandler:",
	} {
		if !delegate.RespondsTo(sel) {
			t.Errorf("no method %s", sel)
		}
	}

	var mu sync.Mutex
	var got []Event
	token := newMacToken()
	macDelegate.Lock()
	macDelegate.open = map[string]func(Event){token: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, e)
	}}
	macDelegate.Unlock()
	defer func() { macDelegate.open = nil }()

	click := func(action string, info objc.ID) []Event {
		t.Helper()
		mu.Lock()
		got = nil
		mu.Unlock()
		fakeResponse.Lock()
		fakeResponse.action, fakeResponse.id, fakeResponse.info = objc.String(action), objc.String("n1"), info
		fakeResponse.Unlock()
		done := make(chan struct{})
		block, err := newBlock(func(*ffi.CallbackArgs) { close(done) })
		if err != nil {
			t.Fatal(err)
		}
		delegate.Send("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", objc.ID(0), resp, block)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the completion handler was not called")
		}
		mu.Lock()
		defer mu.Unlock()
		return got
	}
	present := func(info objc.ID) uintptr {
		t.Helper()
		fakeResponse.Lock()
		fakeResponse.info = info
		fakeResponse.Unlock()
		options := make(chan uintptr, 1)
		block, err := newBlock(func(a *ffi.CallbackArgs) { options <- a.Int(1) })
		if err != nil {
			t.Fatal(err)
		}
		delegate.Send("userNotificationCenter:willPresentNotification:withCompletionHandler:", objc.ID(0), resp, block)
		select {
		case o := <-options:
			return o
		case <-time.After(10 * time.Second):
			t.Fatal("the completion handler was not called")
			return 0
		}
	}
	dict := func(v objc.ID) objc.ID {
		return objc.Class("NSDictionary").Send("dictionaryWithObject:forKey:", v, objc.String(macTokenKey))
	}
	ours := dict(objc.String(token))

	for action, want := range map[string]string{"com.apple.UNNotificationDefaultActionIdentifier": DefaultAction, "open": "open"} {
		if got := click(action, ours); !slices.Equal(got, []Event{{ID: "n1", Action: want}, {ID: "n1", Closed: true, Reason: ClosedDismissed}}) {
			t.Errorf("%s: %+v", action, got)
		}
	}
	if o := present(ours); o != 26 {
		t.Errorf("presented with options %d, want 26 (sound, list, banner)", o)
	}
	for name, info := range map[string]objc.ID{
		"an earlier run's":   dict(objc.String(newMacToken())),
		"the program's own":  0,
		"one with odd infos": dict(objc.Class("NSArray").Send("array")),
	} {
		if got := click("open", info); got != nil {
			t.Errorf("%s notification: %+v", name, got)
		}
		if o := present(info); o != 0 {
			t.Errorf("%s notification presented with options %d", name, o)
		}
	}
}
