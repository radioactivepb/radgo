package eventloop

import (
	"bytes"
	"fmt"
	"runtime"
	"strconv"
)

// goroutineID returns the calling goroutine's ID by parsing the first line
// of its stack ("goroutine 123 [running]:"). It is slow and used only for
// owner checks, which are on in -race builds and with Options.CheckOwner.
func goroutineID() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	id, _ := strconv.ParseUint(string(b), 10, 64)
	return id
}

// ownerCheck panics, wrapping ErrWrongGoroutine, when checks are on and
// the caller is not the owner goroutine. owner zero means not yet bound.
func ownerCheck(on bool, owner uint64, method string) {
	if !on && !raceEnabled || owner == 0 {
		return
	}
	if id := goroutineID(); id != owner {
		panic(fmt.Errorf("%w: %s from goroutine %d, owner %d", ErrWrongGoroutine, method, id, owner))
	}
}
