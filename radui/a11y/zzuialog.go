package a11y

// Not for committing: what a screen reader asks and what it is sent, in
// the file $RADUI_UIA_LOG (radgo #544).

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var (
	zzMu sync.Mutex
	// zzProps and zzPatterns count the provider calls so far.
	zzProps, zzPatterns atomic.Int64
	zzListening         atomic.Int32
)

// zzV is the variant being tried.
var zzV = os.Getenv("ZZ_V")

func zzLog(format string, a ...any) {
	name := os.Getenv("RADUI_UIA_LOG")
	if name == "" {
		return
	}
	zzMu.Lock()
	defer zzMu.Unlock()
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid %d "+format+"\n", append([]any{time.Now().Format("15:04:05.000"), os.Getpid()}, a...)...)
}

var zzQueue = make(chan func(), 64)

func zzRun() {
	for {
		select {
		case f := <-zzQueue:
			f()
		default:
			return
		}
	}
}

var zzAsked atomic.Bool

func dropEvs(evs []uiaEv) {
	for _, e := range evs {
		e.o.release()
	}
}

// IRawElementProviderAdviseEvents, {A407B27B-0F6D-4427-9292-473C7BF93258}.
var iidAdvise = guid{0xa407b27b, 0x0f6d, 0x4427, [8]byte{0x92, 0x92, 0x47, 0x3c, 0x7b, 0xf9, 0x32, 0x58}}

func zzAdvise(what string) func(o *comObject, a *callArgs) uintptr {
	return func(o *comObject, a *callArgs) uintptr {
		var props []int32
		if p := a.word(1); p != 0 {
			// SAFEARRAY on a 64-bit system: data at 16, the count at 24.
			data := *(*uintptr)(ptrAt(p + 16))
			n := *(*uint32)(ptrAt(p + 24))
			for i := range min(n, 40) {
				props = append(props, *(*int32)(ptrAt(data + uintptr(4*i))))
			}
		}
		zzLog("advise %s event %d props %v role %d", what, int32(a.word(0)), props, o.key.role)
		return 0
	}
}

// zzGen marks the runtime IDs of elements made since the window last got
// the keyboard back, for the "newid" variant.
var zzGen atomic.Int32
