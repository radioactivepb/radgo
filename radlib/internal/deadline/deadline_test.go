package deadline

import (
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func TestTimer(t *testing.T) {
	var d Timer
	select {
	case <-d.Done():
		t.Fatal("fired without deadline")
	default:
	}
	d.Set(time.Now().Add(10 * time.Millisecond))
	select {
	case <-d.Done():
	case <-time.After(testutil.Scale(time.Second)):
		t.Fatal("did not fire")
	}
	d.Set(time.Time{})
	select {
	case <-d.Done():
		t.Fatal("cleared deadline still fired")
	default:
	}
	d.Set(time.Now().Add(-time.Second))
	select {
	case <-d.Done():
	default:
		t.Fatal("past deadline did not fire")
	}
	d.Set(time.Now().Add(time.Hour))
	d.Set(time.Now().Add(5 * time.Millisecond))
	select {
	case <-d.Done():
	case <-time.After(testutil.Scale(time.Second)):
		t.Fatal("shortened deadline did not fire")
	}
}
