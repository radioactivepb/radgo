//go:build windows

package power

import (
	"context"
	"testing"
	"time"
)

func TestWindowsRead(t *testing.T) {
	st, err := Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Percent < -1 || st.Percent > 100 {
		t.Errorf("Percent %v", st.Percent)
	}
	t.Logf("%+v", st)
}

func TestWindowsInhibit(t *testing.T) {
	for _, what := range []Inhibition{InhibitIdle, InhibitSleep} {
		release, err := Inhibit(context.Background(), what, "radlib power test")
		if err != nil {
			t.Fatal(err)
		}
		release()
		release() // a second call does nothing
	}
}

func TestWindowsWatchStartsAndStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, err := Watch(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
}
