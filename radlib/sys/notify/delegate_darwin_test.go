package notify

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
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

var testClasses atomic.Int32

// testClassName returns a new name: a class stays, also for -count=2.
func testClassName(s string) string {
	return fmt.Sprintf("RadlibNotifyTest%s%d", s, testClasses.Add(1))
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
	return makeClass(testClassName("Response"), "", []classMethod{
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
	loadUN(t)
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
	macSinks.Lock()
	macSinks.open = map[string]func(Event){token: func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, e)
	}}
	macSinks.Unlock()
	defer func() { macSinks.open = nil }()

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
	present := func() uintptr {
		t.Helper()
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
	if o := present(); o != 27 {
		t.Errorf("presented with options %d, want 27 (badge, sound, list, banner)", o)
	}
	for name, info := range map[string]objc.ID{
		"an earlier run's":   dict(objc.String(newMacToken())),
		"the program's own":  0,
		"one with odd infos": dict(objc.Class("NSArray").Send("array")),
	} {
		if got := click("open", info); got != nil {
			t.Errorf("%s notification: %+v", name, got)
		}
	}
}

// fakeCenter stands for the UNUserNotificationCenter, which only a
// program in an app bundle has.
var fakeCenter struct {
	sync.Mutex
	delegate   objc.ID
	categories objc.ID // NSSet, retained
	sets       int     // calls of setNotificationCategories:
}

func newFakeCenter(t *testing.T) objc.ID {
	t.Helper()
	fakeCenter.delegate, fakeCenter.sets = 0, 0
	fakeCenter.categories = objc.New("NSSet")
	cls := makeClass(testClassName("Center"), "", []classMethod{
		{"delegate", "@@:", func(a *ffi.CallbackArgs) {
			fakeCenter.Lock()
			defer fakeCenter.Unlock()
			a.R0 = uintptr(fakeCenter.delegate)
		}},
		{"setDelegate:", "v@:@", func(a *ffi.CallbackArgs) {
			fakeCenter.Lock()
			defer fakeCenter.Unlock()
			fakeCenter.delegate = objc.ID(a.Int(2))
		}},
		{"getNotificationCategoriesWithCompletionHandler:", "v@:@?", func(a *ffi.CallbackArgs) {
			fakeCenter.Lock()
			c := fakeCenter.categories
			fakeCenter.Unlock()
			ffi.Call((*completionBlock)(a.Ptr(2)).invoke, a.Int(2), uintptr(c))
		}},
		{"setNotificationCategories:", "v@:@", func(a *ffi.CallbackArgs) {
			fakeCenter.Lock()
			defer fakeCenter.Unlock()
			fakeCenter.categories = objc.ID(a.Int(2)).Send("copy")
			fakeCenter.sets++
		}},
	})
	if cls == 0 {
		t.Fatal("no class for the notification center")
	}
	return cls.Send("new")
}

func loadUN(t *testing.T) {
	t.Helper()
	if err := objc.Load(); err != nil {
		t.Fatal(err)
	}
	if err := objc.Framework("UserNotifications"); err != nil {
		t.Fatal(err)
	}
}

// TestMacListen: whose delegate the center has as Notifiers come and go.
func TestMacListen(t *testing.T) {
	loadUN(t)
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	center := newFakeCenter(t)
	current := func() objc.ID { return center.Send("delegate") }
	a := &macUN{center: center, token: newMacToken()}
	b := &macUN{center: center, token: newMacToken()}
	ignore := func(Event) {}

	a.listen(ignore)
	b.listen(ignore)
	if current() == 0 || current() != macDelegate.obj || !a.listening() || !b.listening() {
		t.Fatal("the center has no delegate of ours")
	}
	a.stopListening()
	if !b.listening() || macSink(a.token) != nil || macSink(b.token) == nil {
		t.Error("one Close ended the other Notifier's clicks, or left its own")
	}
	b.stopListening()
	if current() != 0 {
		t.Error("the last Close left the delegate")
	}

	own := objc.New("NSObject")
	defer own.Release()
	center.Send("setDelegate:", own)
	a.listen(ignore)
	if current() != own || a.listening() {
		t.Error("New replaced the program's own delegate")
	}
	if c, _ := a.capabilities(context.Background()); slices.Contains(c, "actions") {
		t.Errorf("capabilities %v with the program's own delegate", c)
	}
	a.stopListening()
	if current() != own {
		t.Error("Close took the program's own delegate away")
	}

	center.Send("setDelegate:", objc.ID(0))
	a.listen(ignore)
	if c, _ := a.capabilities(context.Background()); !slices.Contains(c, "actions") {
		t.Errorf("capabilities %v with our delegate", c)
	}
	center.Send("setDelegate:", own) // later than New
	if a.listening() {
		t.Error("listening beside the program's own delegate")
	}
	a.stopListening()
	if current() != own {
		t.Error("Close took away the delegate that the program set after New")
	}
}

// TestMacRegister: buttons are added to the program's own categories.
func TestMacRegister(t *testing.T) {
	loadUN(t)
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	center := newFakeCenter(t)
	m := &macUN{center: center, token: newMacToken()}
	category := func(id string) objc.ID {
		none := objc.Class("NSArray").Send("array")
		return objc.Class("UNNotificationCategory").Send("categoryWithIdentifier:actions:intentIdentifiers:options:",
			objc.String(id), none, none, uintptr(0))
	}
	have := objc.Class("NSMutableSet").Send("set")
	have.Send("addObject:", category("own"))
	have.Send("addObject:", category(macCategoryPrefix+"earlier run"))
	center.Send("setNotificationCategories:", have)
	fakeCenter.sets = 0

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	one := macButtonsOf([]Action{{"open", "Open"}, {"later", "Later"}})
	two := macButtonsOf([]Action{{"stop", "Stop"}})
	for _, b := range []macButtons{{}, one, one, two} {
		if err := m.register(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if fakeCenter.sets != 2 {
		t.Errorf("the categories were set %d times, want 2", fakeCenter.sets)
	}
	var got []string
	for _, c := range fakeCenter.categories.Send("allObjects").Items() {
		s := c.Send("identifier").GoString()
		for _, a := range c.Send("actions").Items() {
			s += " " + a.Send("identifier").GoString() + "=" + a.Send("title").GoString()
		}
		got = append(got, s)
	}
	want := []string{"own", one.category + " open=Open later=Later", two.category + " stop=Stop"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("categories\n%q, want\n%q", got, want)
	}
}
