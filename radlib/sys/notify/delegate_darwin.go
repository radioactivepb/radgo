package notify

import (
	"context"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// macOS tells a program about clicks through the delegate of its
// UNUserNotificationCenter. There is one center for the process, and so
// one delegate object for all Notifiers; a notification carries the token
// of the Notifier that sent it. The program may have a delegate of its
// own: that one stays, and then no clicks are reported here.

// macDelegate is the delegate object. Its mutex is held while the center
// is asked for its delegate or given one, so the delegate's methods, for
// which macOS waits, don't take it.
var macDelegate struct {
	sync.Mutex
	made bool    // tried to make obj
	obj  objc.ID // 0 if it could not be made
}

// macSinks is who listens, by token. No message is sent under its mutex.
var macSinks struct {
	sync.Mutex
	open map[string]func(Event)
}

const macDelegateName = "RadlibNotifyDelegate"

// listen reports clicks on the Notifier's notifications to emit, unless
// the program has a delegate of its own. The caller holds an autorelease
// pool.
func (m *macUN) listen(emit func(Event)) {
	d := &macDelegate
	d.Lock()
	defer d.Unlock()
	if !d.made {
		d.made = true
		if cls := macDelegateClass(); cls != 0 {
			d.obj = cls.Send("new") // the center does not retain it
		}
	}
	if d.obj == 0 {
		return
	}
	macSinks.Lock()
	if macSinks.open == nil {
		macSinks.open = map[string]func(Event){}
	}
	macSinks.open[m.token] = emit
	macSinks.Unlock()
	if m.center.Send("delegate") == 0 {
		m.center.Send("setDelegate:", d.obj)
	}
}

// listening reports whether clicks come here: the program may have set a
// delegate of its own, before New or after.
func (m *macUN) listening() bool {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	d := &macDelegate
	d.Lock()
	defer d.Unlock()
	return d.obj != 0 && m.center.Send("delegate") == d.obj
}

func (m *macUN) stopListening() {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	d := &macDelegate
	d.Lock()
	defer d.Unlock()
	macSinks.Lock()
	delete(macSinks.open, m.token)
	last := len(macSinks.open) == 0
	macSinks.Unlock()
	if last && d.obj != 0 && m.center.Send("delegate") == d.obj {
		m.center.Send("setDelegate:", objc.ID(0))
	}
}

// macSink is where the clicks of the Notifier with that token go, nil if
// it is not open: the notification is another run's, or not from here.
func macSink(token string) func(Event) {
	macSinks.Lock()
	defer macSinks.Unlock()
	return macSinks.open[token]
}

// register makes sure that macOS knows the set of buttons. Sets stay with
// the center, where the program may have some of its own.
func (m *macUN) register(ctx context.Context, b macButtons) error {
	if b.category == "" {
		return nil
	}
	if err := macCategories.lock(ctx); err != nil {
		return err
	}
	defer macCategories.unlock()
	macCategories.use(b.category)
	known, err := m.categories(ctx)
	if err != nil {
		return err
	}
	defer known.Release()
	all := objc.Class("NSMutableSet").Send("set")
	for _, c := range known.Send("allObjects").Items() {
		switch id := c.Send("identifier").GoString(); {
		case id == b.category:
			return nil
		case macCategories.keep(id):
			all.Send("addObject:", c)
		}
	}
	actions := objc.Class("NSMutableArray").Send("array")
	for _, a := range b.actions {
		// No options: like the other systems, macOS leaves it to the
		// program whether to come to the front.
		actions.Send("addObject:", objc.Class("UNNotificationAction").Send("actionWithIdentifier:title:options:",
			objc.String(a.ID), objc.String(a.Label), uintptr(0)))
	}
	all.Send("addObject:", objc.Class("UNNotificationCategory").Send("categoryWithIdentifier:actions:intentIdentifiers:options:",
		objc.String(b.category), actions, objc.Class("NSArray").Send("array"), uintptr(1))) // 1: tell when it is dismissed
	m.center.Send("setNotificationCategories:", all)
	// It says nothing when it is done, and a notification that is quicker
	// shows no buttons. The answer to another question comes after it.
	known, err = m.categories(ctx)
	known.Release()
	return err
}

// categories asks for the center's categories, an NSSet that the caller
// releases.
func (m *macUN) categories(ctx context.Context) (objc.ID, error) {
	ch := make(chan objc.ID, 1)
	block, err := newBlock(func(a *ffi.CallbackArgs) { ch <- objc.ID(a.Int(1)).Retain() })
	if err != nil {
		return 0, err
	}
	m.center.Send("getNotificationCategoriesWithCompletionHandler:", block)
	return await(ctx, ch)
}

// macDelegateClass makes the class of the delegate object, or returns 0.
//
// macOS calls the methods on the main thread, which waits while they run
// on another goroutine: they must not wait for it.
var macDelegateClass = sync.OnceValue(func() objc.ID {
	return makeClass(macDelegateName, "UNUserNotificationCenterDelegate", []classMethod{
		{"userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", "v@:@@@?", func(a *ffi.CallbackArgs) {
			defer runOnMain(a.Int(4))
			macResponse(objc.ID(a.Int(3)))
		}},
		{"userNotificationCenter:willPresentNotification:withCompletionHandler:", "v@:@@@?", func(a *ffi.CallbackArgs) {
			// Asked only while the program is in front. Now that there is a
			// delegate, macOS shows nothing then without this answer, also
			// not what the program sends without a Notifier.
			const badge, sound, list, banner = 1 << 0, 1 << 1, 1 << 3, 1 << 4
			pool := objc.PoolPush()
			defer objc.PoolPop(pool)
			if b := (*completionBlock)(a.Ptr(4)); b != nil {
				ffi.Call(b.invoke, a.Int(4), badge|sound|list|banner)
			}
		}},
	})
})

// macResponse reports what the user did, a UNNotificationResponse.
func macResponse(r objc.ID) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	req := r.Send("notification").Send("request")
	emit := macSink(macToken(req))
	if emit == nil {
		return
	}
	for _, e := range macEvents(req.Send("identifier").GoString(), r.Send("actionIdentifier").GoString()) {
		emit(e)
	}
}

// macToken reads the token add put into a UNNotificationRequest.
func macToken(req objc.ID) string {
	t := req.Send("content").Send("userInfo").Send("objectForKey:", objc.String(macTokenKey))
	if t == 0 || !t.SendBool("isKindOfClass:", objc.Class("NSString")) {
		return ""
	}
	return t.GoString()
}

// runOnMain has the main thread call a block without arguments, later. It
// copies the block.
func runOnMain(block uintptr) {
	if block != 0 {
		ffi.Call(objc.Func("dispatch_async"), mainQueue(), block)
	}
}

var mainQueue = func() uintptr { return objc.Func("_dispatch_main_q") } // tests have no main thread to run it

type classMethod struct {
	sel, types string
	fn         func(*ffi.CallbackArgs)
}

// makeClass registers a subclass of NSObject with the methods, or returns
// 0. The class stays for the life of the process.
func makeClass(name, protocol string, methods []classMethod) objc.ID {
	allocate, add, register, dispose := objc.Func("objc_allocateClassPair"), objc.Func("class_addMethod"),
		objc.Func("objc_registerClassPair"), objc.Func("objc_disposeClassPair")
	if allocate == 0 || add == 0 || register == 0 || dispose == 0 {
		return 0
	}
	cname := ffi.CString(name)
	defer runtime.KeepAlive(cname)
	cls := ffi.Call(allocate, uintptr(objc.Class("NSObject")), uintptr(unsafe.Pointer(&cname[0])), 0)
	if cls == 0 {
		return 0
	}
	var made []*ffi.Callback
	for _, m := range methods {
		types := ffi.CString(m.types)
		cb, err := ffi.NewCallback(m.fn)
		if err == nil {
			made = append(made, cb)
		}
		ok := err == nil && ffi.Call(add, cls, uintptr(objc.Sel(m.sel)), cb.Addr(), uintptr(unsafe.Pointer(&types[0])))&0xff != 0
		runtime.KeepAlive(types)
		if !ok {
			for _, cb := range made {
				cb.Free()
			}
			ffi.Call(dispose, cls)
			return 0
		}
	}
	if get, addProtocol := objc.Func("objc_getProtocol"), objc.Func("class_addProtocol"); get != 0 && addProtocol != 0 && protocol != "" {
		pname := ffi.CString(protocol)
		if p := ffi.Call(get, uintptr(unsafe.Pointer(&pname[0]))); p != 0 {
			ffi.Call(addProtocol, cls, p)
		}
		runtime.KeepAlive(pname)
	}
	ffi.Call(register, cls)
	return objc.ID(cls)
}
