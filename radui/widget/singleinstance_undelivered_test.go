package widget

import (
	"context"
	"testing"
	"time"
)

// When the running copy quits without taking the message, the later launch
// runs in its place.
func TestAppInstanceTakesOverFromEndingCopy(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceEnding"
	first, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { first.Close() })
	second, err := startInstance(context.Background(), id, []string{"report.txt"})
	if err != nil {
		t.Fatalf("nobody has report.txt, and no copy runs: %v", err)
	}
	second.Close()
}
