package darwin

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radlib-go/sys/ffi"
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
// class already exists it is returned as is.
func DefineClass(name, super string, protocols []string, methods []Method) (ID, error) {
	defineMu.Lock()
	defer defineMu.Unlock()
	if c := Class(name); c != 0 {
		return c, nil
	}
	imp, err := ffi.Stub()
	if err != nil {
		return 0, err
	}
	sup := Class(super)
	if sup == 0 {
		return 0, errors.New("darwin: no class " + super)
	}
	n := ffi.CString(name)
	cls := ID(ffi.Call(Func("objc_allocateClassPair"), uintptr(sup), uintptr(unsafe.Pointer(&n[0])), 0))
	runtime.KeepAlive(n)
	if cls == 0 {
		return 0, errors.New("darwin: cannot define class " + name)
	}
	for _, p := range protocols {
		pn := ffi.CString(p)
		proto := ffi.Call(Func("objc_getProtocol"), uintptr(unsafe.Pointer(&pn[0])))
		runtime.KeepAlive(pn)
		if proto != 0 {
			ffi.Call(Func("class_addProtocol"), uintptr(cls), proto)
		}
	}
	for _, m := range methods {
		ty := ffi.CString(m.Types)
		ok := ffi.Call(Func("class_addMethod"), uintptr(cls), uintptr(Sel(m.Sel)), imp, uintptr(unsafe.Pointer(&ty[0])))
		runtime.KeepAlive(ty)
		if ok&0xff == 0 {
			return 0, errors.New("darwin: cannot add method " + m.Sel + " to " + name)
		}
	}
	ffi.Call(Func("objc_registerClassPair"), uintptr(cls))
	clsCache.Store(name, cls)
	return cls, nil
}

// Reply is what a stub-implemented method returns; see ffi.StubReply.
type Reply = ffi.StubReply

// SetReply sets the reply of every stub-implemented method with this
// selector, in every class.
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
