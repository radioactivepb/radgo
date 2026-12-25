package idle

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestIdleSince(t *testing.T) {
	for _, tc := range []struct {
		now, last uint32
		want      time.Duration
	}{
		{1000, 400, 600 * time.Millisecond},
		{5, 0xFFFFFFFB, 10 * time.Millisecond}, // across the 49.7-day wrap
		{7, 7, 0},
		{1000, 1016, 0},     // the input's tick a little ahead of now
		{0xFFFFFFF0, 16, 0}, // and across the wrap
		{100_000, 160_001, (1<<32 - 60_001) * time.Millisecond}, // past the margin
	} {
		if got := idleSince(tc.now, tc.last); got != tc.want {
			t.Errorf("idleSince(%d, %d) = %v, want %v", tc.now, tc.last, got, tc.want)
		}
	}
}

func TestLockedFromInfo(t *testing.T) {
	info := func(level uint32, flags int32) []byte {
		b := make([]byte, 64)
		binary.LittleEndian.PutUint32(b[0:], level)
		binary.LittleEndian.PutUint32(b[8:], 3)  // SessionId
		binary.LittleEndian.PutUint32(b[12:], 0) // SessionState: active
		binary.LittleEndian.PutUint32(b[16:], uint32(flags))
		return b
	}
	if l, err := lockedFromInfo(info(1, 0)); err != nil || !l {
		t.Errorf("WTS_SESSIONSTATE_LOCK: %v, %v", l, err)
	}
	if l, err := lockedFromInfo(info(1, 1)); err != nil || l {
		t.Errorf("WTS_SESSIONSTATE_UNLOCK: %v, %v", l, err)
	}
	if _, err := lockedFromInfo(info(1, -1)); err == nil {
		t.Error("WTS_SESSIONSTATE_UNKNOWN gave no error")
	}
	if _, err := lockedFromInfo(info(2, 0)); err == nil {
		t.Error("level 2 accepted")
	}
	if _, err := lockedFromInfo(make([]byte, 19)); err == nil {
		t.Error("short buffer accepted")
	}
}
