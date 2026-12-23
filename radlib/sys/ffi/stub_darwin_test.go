package ffi

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"unsafe"
)

func TestStubEntryLayout(t *testing.T) {
	var e stubEntry
	if unsafe.Sizeof(e) != stubEntrySize || unsafe.Offsetof(e.flags) != 56 || unsafe.Offsetof(e.retain) != 64 || unsafe.Offsetof(e.copy) != 72 || unsafe.Offsetof(e.f) != 24 {
		t.Fatal("stubEntry layout no longer matches the assembly")
	}
	if unsafe.Sizeof(StubCall{}) != 128 {
		t.Fatal("StubCall size no longer matches the assembly")
	}
}

// objcLib loads the Objective-C runtime and Foundation for the tests.
type objcLib struct {
	getClass, registerName, msgSend, allocPair, registerPair, addMethod, release uintptr
}

func loadObjC(t *testing.T) objcLib {
	t.Helper()
	objc, err := Open("/usr/lib/libobjc.A.dylib", RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open("/System/Library/Frameworks/Foundation.framework/Foundation", RTLD_NOW); err != nil {
		t.Fatal(err)
	}
	return objcLib{
		getClass: objc.MustSym("objc_getClass"), registerName: objc.MustSym("sel_registerName"),
		msgSend: objc.MustSym("objc_msgSend"), allocPair: objc.MustSym("objc_allocateClassPair"),
		registerPair: objc.MustSym("objc_registerClassPair"), addMethod: objc.MustSym("class_addMethod"),
		release: objc.MustSym("objc_release"),
	}
}

func (o objcLib) sel(name string) uintptr {
	b := CString(name)
	defer runtime.KeepAlive(b)
	return Call(o.registerName, uintptr(unsafe.Pointer(&b[0])))
}

func (o objcLib) class(name string) uintptr {
	b := CString(name)
	defer runtime.KeepAlive(b)
	return Call(o.getClass, uintptr(unsafe.Pointer(&b[0])))
}

func TestStubAsMethod(t *testing.T) {
	o := loadObjC(t)
	imp, err := Stub()
	if err != nil {
		t.Fatal(err)
	}
	// A subclass of NSObject whose methods all go to the stub.
	stubTestRuns++
	name := CString(fmt.Sprintf("RadlibStubTest%d", stubTestRuns))
	cls := Call(o.allocPair, o.class("NSObject"), uintptr(unsafe.Pointer(&name[0])), 0)
	if cls == 0 {
		t.Fatal("objc_allocateClassPair failed")
	}
	methods := map[string]string{
		"answer":         "q@:",
		"isReady":        "c@:",
		"range":          "{_NSRange=QQ}@:",
		"scale":          "d@:",
		"bounds":         "{CGRect={CGPoint=dd}{CGSize=dd}}@:",
		"take:range:at:": "v@:@{_NSRange=QQ}{CGPoint=dd}",
		"ignored":        "v@:",
		"keep:":          "v@:@",
	}
	for m, types := range methods {
		ty := CString(types)
		if Call(o.addMethod, cls, o.sel(m), imp, uintptr(unsafe.Pointer(&ty[0]))) == 0 {
			t.Fatalf("class_addMethod %s failed", m)
		}
		runtime.KeepAlive(ty)
	}
	Call(o.registerPair, cls)
	runtime.KeepAlive(name)

	SetStubReply(o.sel("answer"), StubReply{R0: 42})
	SetStubReply(o.sel("isReady"), StubReply{R0: 1})
	SetStubReply(o.sel("range"), StubReply{R0: 3, R1: 7})
	SetStubReply(o.sel("scale"), StubReply{F: [4]float64{2.5}})
	SetStubReply(o.sel("bounds"), StubReply{F: [4]float64{1, 2, 3, 4}, Stret: true})
	SetStubReply(o.sel("take:range:at:"), StubReply{Record: true, Retain: 1 << 2})

	obj := Call(o.msgSend, Call(o.msgSend, cls, o.sel("alloc")), o.sel("init"))
	send := func(sel string) *Frame {
		f := new(Frame)
		f.Int(obj).Int(o.sel(sel))
		return f
	}
	if r := Call(o.msgSend, obj, o.sel("answer")); r != 42 {
		t.Errorf("answer = %d", r)
	}
	if r := Call(o.msgSend, obj, o.sel("isReady")); r&0xff != 1 {
		t.Errorf("isReady = %d", r)
	}
	f := send("range")
	f.Call(o.msgSend)
	if f.R0 != 3 || f.R1 != 7 {
		t.Errorf("range = %d, %d", f.R0, f.R1)
	}
	f = send("scale")
	f.Call(o.msgSend)
	if f.F[0] != 2.5 {
		t.Errorf("scale = %v", f.F[0])
	}
	if runtime.GOARCH == "arm64" {
		f = send("bounds")
		f.Call(o.msgSend)
		if f.F != [4]float64{1, 2, 3, 4} {
			t.Errorf("bounds = %v", f.F)
		}
	} else {
		var r [4]float64
		objc, _ := Open("/usr/lib/libobjc.A.dylib", RTLD_NOW)
		f = new(Frame)
		f.Ptr(unsafe.Pointer(&r)).Int(obj).Int(o.sel("bounds"))
		f.Call(objc.MustSym("objc_msgSend_stret"))
		if r != [4]float64{1, 2, 3, 4} {
			t.Errorf("bounds = %v", r)
		}
	}
	if r := Call(o.msgSend, obj, o.sel("ignored")); r != 0 {
		t.Errorf("ignored = %d", r)
	}
	StubCalls() // drop anything earlier

	// A recorded call keeps its arguments, and its object argument is
	// retained: the string survives its pool.
	str := CString("recorded")
	nsstr := Call(o.msgSend, o.class("NSString"), o.sel("stringWithUTF8String:"), uintptr(unsafe.Pointer(&str[0])))
	pool := Call(loadSym(t, "objc_autoreleasePoolPush"))
	f = send("take:range:at:")
	f.Int(nsstr).Int(5).Int(9).Float(1.5).Float(-2)
	f.Call(o.msgSend)
	Call(loadSym(t, "objc_autoreleasePoolPop"), pool)
	calls, lost := StubCalls()
	if len(calls) != 1 || lost != 0 {
		t.Fatalf("%d calls recorded, %d lost", len(calls), lost)
	}
	c := calls[0]
	if c.Ints[0] != obj || c.Ints[1] != o.sel("take:range:at:") || c.Ints[2] != nsstr || c.Ints[3] != 5 || c.Ints[4] != 9 || c.Floats[0] != 1.5 || c.Floats[1] != -2 {
		t.Errorf("recorded %+v", c)
	}
	utf8 := Call(o.msgSend, c.Ints[2], o.sel("UTF8String"))
	if GoString(utf8) != "recorded" {
		t.Errorf("retained string reads %q", GoString(utf8))
	}
	Call(o.release, c.Ints[2])
	if calls, _ := StubCalls(); len(calls) != 0 {
		t.Errorf("StubCalls again returned %d calls", len(calls))
	}

	// Copy records a copy: changing the caller's mutable string after the
	// call doesn't change it.
	SetStubReply(o.sel("keep:"), StubReply{Record: true, Copy: 1 << 2})
	mut := Call(o.msgSend, Call(o.msgSend, o.class("NSMutableString"), o.sel("alloc")), o.sel("initWithUTF8String:"), uintptr(unsafe.Pointer(&str[0])))
	Call(o.msgSend, obj, o.sel("keep:"), mut)
	Call(o.msgSend, mut, o.sel("setString:"), Call(o.msgSend, o.class("NSString"), o.sel("string")))
	calls, _ = StubCalls()
	if len(calls) != 1 || calls[0].Ints[2] == mut || calls[0].Ints[2] == 0 {
		t.Fatalf("copy: %+v (original %#x)", calls, mut)
	}
	if got := GoString(Call(o.msgSend, calls[0].Ints[2], o.sel("UTF8String"))); got != "recorded" {
		t.Errorf("copied string reads %q", got)
	}
	Call(o.release, calls[0].Ints[2])
	Call(o.release, mut)

	// Notify calls its function once per batch of recorded calls: here
	// -[NSMutableArray addObject:], so the array counts the calls.
	arr := Call(o.msgSend, o.class("NSMutableArray"), o.sel("array"))
	Call(o.msgSend, arr, o.sel("retain"))
	SetStubNotify(o.msgSend, arr, o.sel("addObject:"), o.class("NSObject"), 0)
	count := func() uintptr { return Call(o.msgSend, arr, o.sel("count")) }
	Call(o.msgSend, obj, o.sel("answer"))
	if n := count(); n != 0 {
		t.Errorf("notified %d times for an unrecorded call", n)
	}
	for range 3 {
		f = send("take:range:at:")
		f.Int(0).Int(0).Int(0)
		f.Call(o.msgSend)
	}
	if n := count(); n != 1 {
		t.Errorf("notified %d times for one batch, want 1", n)
	}
	StubCalls()
	f = send("take:range:at:")
	f.Int(0).Int(0).Int(0)
	f.Call(o.msgSend)
	if n := count(); n != 2 {
		t.Errorf("notified %d times after a second batch, want 2", n)
	}
	SetStubNotify(0, 0, 0, 0, 0)
	StubCalls()
	f = send("take:range:at:")
	f.Int(0).Int(0).Int(0)
	f.Call(o.msgSend)
	if n := count(); n != 2 {
		t.Errorf("notified with notification off")
	}
	StubCalls()

	// A trigger calls its function at the first recorded call of its
	// selector only, also when others came before it.
	SetStubTrigger(o.sel("take:range:at:"), o.msgSend, arr, o.sel("addObject:"), o.class("NSObject"), 0)
	Call(o.msgSend, obj, o.sel("answer"))
	if n := count(); n != 2 {
		t.Errorf("triggered by another selector")
	}
	for range 2 {
		f = send("take:range:at:")
		f.Int(0).Int(0).Int(0)
		f.Call(o.msgSend)
	}
	if n := count(); n != 3 {
		t.Errorf("triggered %d times, want once", int(n)-2)
	}
	SetStubTrigger(o.sel("take:range:at:"), o.msgSend, arr, o.sel("addObject:"), o.class("NSObject"), 0)
	SetStubTrigger(0, 0, 0, 0, 0, 0)
	f = send("take:range:at:")
	f.Int(0).Int(0).Int(0)
	f.Call(o.msgSend)
	if n := count(); n != 3 {
		t.Errorf("triggered after the trigger was taken away")
	}
	StubCalls()
	Call(o.release, arr)

	// Overflow is counted, not written past the end.
	for range maxStubCalls + 5 {
		f = send("take:range:at:")
		f.Int(0).Int(0).Int(0)
		f.Call(o.msgSend)
	}
	if calls, lost := StubCalls(); len(calls) != maxStubCalls || lost != 5 {
		t.Errorf("after overflow: %d calls, %d lost", len(calls), lost)
	}
}

// Calls on other threads while StubCalls reads arrive whole and once.
func TestStubCallsThreads(t *testing.T) {
	imp, err := Stub()
	if err != nil {
		t.Fatal(err)
	}
	o := loadObjC(t)
	sel := o.sel("radlibStubThreads:")
	if err := SetStubReply(sel, StubReply{Record: true}); err != nil {
		t.Fatal(err)
	}
	StubCalls()
	const threads, each = 4, 20000
	var wg sync.WaitGroup
	for id := range uintptr(threads) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range uintptr(each) {
				Call(imp, id, sel, i, i^id, ^i, id)
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	got, dropped := 0, 0
	var next [threads]uintptr
	for last := false; !last; {
		select {
		case <-done:
			last = true
		default:
		}
		calls, lost := StubCalls()
		got, dropped = got+len(calls), dropped+lost
		for _, c := range calls {
			id, i := c.Ints[0], c.Ints[2]
			if c.Ints[1] != sel || id >= threads || c.Ints[3] != i^id || c.Ints[4] != ^i || c.Ints[5] != id {
				t.Fatalf("torn call %x", c.Ints)
			}
			if i < next[id] {
				t.Fatalf("thread %d: call %d after %d", id, i, next[id])
			}
			next[id] = i + 1
		}
	}
	if got+dropped != threads*each {
		t.Errorf("%d calls read and %d lost, want %d", got, dropped, threads*each)
	}
}

var stubTestRuns int

func loadSym(t *testing.T, name string) uintptr {
	objc, err := Open("/usr/lib/libobjc.A.dylib", RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	return objc.MustSym(name)
}
