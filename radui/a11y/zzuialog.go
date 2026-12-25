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
