package darwin

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// Classes defined at run time. Their methods are implemented by
// radlib-go's ffi.Stub, which answers from replies set with Reply and
// records the calls Recorded returns: AppKit can ask such an object
// questions and tell it things without C calling into Go.

// Method describes one method of a class made with DefineClass.
type Method struct {
	Sel   string // selector name, such as "insertText:replacementRange:"
	Types string // Objective-C type encoding, such as "v@:@{_NSRange=QQ}"
}

var defineMu sync.Mutex

// DefineClass creates and registers a subclass of super whose methods are
// all answered by the stub, and which adopts the named protocols. If the
// class already exists it is returned as is, without checking its
// superclass or methods. It is safe to call from any goroutine (calls
// are serialized). It returns an error if super is not a class, the
// runtime cannot allocate the class, or the stub cannot be installed
// for a method (see AddMethods); on that error the class is not
// registered and the name may be defined again. A registered class
// cannot be removed; define each name once.
func DefineClass(name, super string, protocols []string, methods []Method) (ID, error) {
	defineMu.Lock()
	defer defineMu.Unlock()
	if c := Class(name); c != 0 {
		return c, nil
	}
	sup := Class(super)
	if sup == 0 {
		return 0, errors.New("darwin: no class " + super)
	}
	n := ffi.CString(name)
	cls, err := buildClass(
		func() (uintptr, error) {
			if c := ffi.Call(Func("objc_allocateClassPair"), uintptr(sup), uintptr(unsafe.Pointer(&n[0])), 0); c != 0 {
				return c, nil
			}
			return 0, errors.New("darwin: cannot define class " + name)
		},
		func(cls uintptr) error {
			for _, p := range protocols {
				pn := ffi.CString(p)
				proto := ffi.Call(Func("objc_getProtocol"), uintptr(unsafe.Pointer(&pn[0])))
				runtime.KeepAlive(pn)
				if proto != 0 {
					ffi.Call(Func("class_addProtocol"), cls, proto)
				}
			}
			return addMethods(ID(cls), name, methods)
		},
		func(cls uintptr) { ffi.Call(Func("objc_registerClassPair"), cls) },
		// The pair was never registered, so disposing of it is allowed
		// and frees the name for a later attempt (issue #8).
		func(cls uintptr) { ffi.Call(Func("objc_disposeClassPair"), cls) },
	)
	runtime.KeepAlive(n)
	if err != nil {
		return 0, err
	}
	clsCache.Store(name, ID(cls))
	return ID(cls), nil
}

// AddMethods adds stub-implemented methods to an existing class, such as
// one made with DefineClass. Methods the class already has are left as
// they are. It returns an error if cls is nil or the method stub cannot
// be loaded or installed. Safe to call from any goroutine.
func AddMethods(cls ID, methods []Method) error {
	defineMu.Lock()
	defer defineMu.Unlock()
	if cls == 0 {
		return errors.New("darwin: nil class")
	}
	return addMethods(cls, ClassName(cls), methods)
}

func addMethods(cls ID, name string, methods []Method) error {
	imp, err := ffi.Stub()
	if err != nil {
		return err
	}
	for _, m := range methods {
		if ffi.Call(Func("class_getInstanceMethod"), uintptr(cls), uintptr(Sel(m.Sel))) != 0 &&
			ffi.Call(Func("class_getMethodImplementation"), uintptr(cls), uintptr(Sel(m.Sel))) == imp {
			continue
		}
		ty := ffi.CString(m.Types)
		ok := ffi.Call(Func("class_addMethod"), uintptr(cls), uintptr(Sel(m.Sel)), imp, uintptr(unsafe.Pointer(&ty[0])))
		runtime.KeepAlive(ty)
		if ok&0xff == 0 {
			return errors.New("darwin: cannot add method " + m.Sel + " to " + name)
		}
	}
	return nil
}

// ClassOf returns the class of an object.
func ClassOf(id ID) ID { return ID(ffi.Call(Func("object_getClass"), uintptr(id))) }

// ClassName returns a class's name.
func ClassName(cls ID) string { return ffi.GoString(ffi.Call(Func("class_getName"), uintptr(cls))) }

// Reply is what a stub-implemented method returns; see ffi.StubReply.
type Reply = ffi.StubReply

// SetReply sets the reply of every stub-implemented method with this
// selector, in every class, replacing an earlier reply for it. Set
// replies from the thread that runs the AppKit code that calls back. It
// returns an error for a nil selector or when the stub's fixed table of
// replies is full (see ffi.SetStubReply).
func SetReply(sel string, r Reply) error { return ffi.SetStubReply(uintptr(Sel(sel)), r) }

// Call is a recorded call to a stub-implemented method.
type Call struct {
	Self ID
	Sel  SEL
	ffi.StubCall
}

// Recorded returns the calls recorded since it was last called, oldest
// first, and how many were lost to overflow.
func Recorded() ([]Call, int) {
	raw, lost := ffi.StubCalls()
	out := make([]Call, len(raw))
	for i, c := range raw {
		out[i] = Call{Self: ID(c.Ints[0]), Sel: SEL(c.Ints[1]), StubCall: c}
	}
	return out, lost
}

// NotifyRecorded makes a stub-implemented method that records a call
// also send [target sel:arg], once until Recorded is next called, so that
// the thread which reads the calls notices them. For example, target
// NSApp, sel "postEvent:atStart:" and an application-defined event end a
// wait in nextEventMatchingMask. The message is sent on whatever thread
// AppKit called the method on. A zero target stops it.
func NotifyRecorded(target ID, sel string, arg ID) {
	if target == 0 {
		ffi.SetStubNotify(0, 0, 0, 0, 0)
		return
	}
	ffi.SetStubNotify(Func("objc_msgSend"), uintptr(target), uintptr(Sel(sel)), uintptr(arg), 0)
}

// TriggerRecorded makes the next recorded call of the stub-implemented
// method sel also send [target msg:arg], once, before the message of
// NotifyRecorded: for an answer that cannot wait until the app's loop
// runs again. The message is sent on the thread that called the method. A
// zero target takes it away.
//
// Experimental: this function may change in a later release.
func TriggerRecorded(sel string, target ID, msg string, arg ID) {
	if target == 0 {
		ffi.SetStubTrigger(0, 0, 0, 0, 0, 0)
		return
	}
	ffi.SetStubTrigger(uintptr(Sel(sel)), Func("objc_msgSend"), uintptr(target), uintptr(Sel(msg)), uintptr(arg), 0)
}

var (
	handlersMu sync.Mutex
	handlers   []*func(Call) bool
)

// HandleRecorded registers f to take recorded calls that its owner
// knows: Dispatch offers each call to the handlers in the order they
// were registered, and f returns true for a call it took. Calls are
// offered on the thread that runs Dispatch (for package window, the
// main thread, while it polls). The returned function unregisters f.
//
// f must recognise calls by their receiver (Call.Self) without
// messaging it: an object may have been released since it was called.
func HandleRecorded(f func(Call) bool) (remove func()) {
	handlersMu.Lock()
	defer handlersMu.Unlock()
	p := &f
	handlers = append(handlers, p)
	return func() {
		handlersMu.Lock()
		defer handlersMu.Unlock()
		for i, h := range handlers {
			if h == p {
				handlers = append(handlers[:i:i], handlers[i+1:]...)
				return
			}
		}
	}
}

// Dispatch offers calls to the handlers registered with HandleRecorded
// and returns, in order, those none took.
func Dispatch(calls []Call) []Call {
	handlersMu.Lock()
	hs := append([]*func(Call) bool(nil), handlers...)
	handlersMu.Unlock()
	if len(hs) == 0 {
		return calls
	}
	rest := calls[:0:0]
	for _, c := range calls {
		taken := false
		for _, h := range hs {
			if (*h)(c) {
				taken = true
				break
			}
		}
		if !taken {
			rest = append(rest, c)
		}
	}
	return rest
}

// Arg returns the n-th integer argument, counting self as 0, as an object.
func (c Call) Arg(n int) ID { return ID(c.Ints[n]) }

// Text returns the characters of an NSString or NSAttributedString.
func (id ID) Text() string {
	if id == 0 {
		return ""
	}
	if id.SendBool("isKindOfClass:", Class("NSAttributedString")) {
		return id.Send("string").GoString()
	}
	return id.GoString()
}

// SelName returns a selector's name.
func SelName(s SEL) string { return ffi.GoString(ffi.Call(Func("sel_getName"), uintptr(s))) }
