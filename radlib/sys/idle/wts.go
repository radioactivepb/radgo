package idle

import (
	"encoding/binary"
	"fmt"
	"time"
)

// The Windows backend (windows.go) keeps the helpers that do not call
// Windows here, so they build and are tested everywhere.

// idleSince is the time between the tick count of the last input and
// now, both from GetTickCount: milliseconds since boot that wrap after
// 49.7 days. The 32-bit difference is right across a wrap.
//
// GetLastInputInfo's tick is not promised to increase (a gap between the
// input and desktop threads, or SendInput with its own tick), so it can
// be a little later than now: that is input just made, not 49.7 days ago.
func idleSince(now, last uint32) time.Duration {
	if ahead := last - now; ahead <= maxInputAhead {
		return 0
	}
	return time.Duration(now-last) * time.Millisecond
}

// maxInputAhead is how many milliseconds later than now the tick of the
// last input may be and still be read as "now".
const maxInputAhead = 60_000

// WTSINFOEXW: DWORD Level, then the WTSINFOEX_LEVEL1_W union member,
// which holds LARGE_INTEGERs and so starts at offset 8 on every
// architecture: SessionId (8), SessionState (12), SessionFlags (16).
const (
	wtsInfoExLevelOffset = 0
	wtsInfoExFlagsOffset = 16

	wtsSessionStateLock   = 0 // WTS_SESSIONSTATE_LOCK
	wtsSessionStateUnlock = 1 // WTS_SESSIONSTATE_UNLOCK
)

// lockedFromInfo reads the lock state from a WTSINFOEXW that
// WTSQuerySessionInformationW returned for WTSSessionInfoEx.
func lockedFromInfo(b []byte) (bool, error) {
	if len(b) < wtsInfoExFlagsOffset+4 {
		return false, fmt.Errorf("idle: WTSINFOEXW of %d bytes", len(b))
	}
	if lvl := binary.LittleEndian.Uint32(b[wtsInfoExLevelOffset:]); lvl != 1 {
		return false, fmt.Errorf("idle: WTSINFOEXW level %d", lvl)
	}
	switch flags := int32(binary.LittleEndian.Uint32(b[wtsInfoExFlagsOffset:])); flags {
	case wtsSessionStateLock:
		return true, nil
	case wtsSessionStateUnlock:
		return false, nil
	default:
		return false, fmt.Errorf("idle: the session's lock state is unknown (flags %d)", flags)
	}
}
