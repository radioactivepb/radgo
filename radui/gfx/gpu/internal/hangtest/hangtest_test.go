package hangtest

import (
	"errors"
	"slices"
	"testing"
)

var hang = errors.New("metal: Caused GPU Hang Error (00000003:" + hung + ")")

// stopped reports whether Check ended the run.
func stopped(t testing.TB, err error) (yes bool) {
	defer func() { yes = recover() != nil }()
	Check(t, err)
	return false
}

func TestScene(t *testing.T) {
	defer func(n int) { left = n }(left)
	left = redraws
	var log []string
	for _, name := range []string{"one", "two", "three"} {
		t.Run(name, func(t *testing.T) {
			var run func()
			run = func() {
				defer Scene(t, run)()
				Before(t, func() { log = append(log, name+" closed") })
				defer func() { log = append(log, name+" deferred") }()
				Check(t, nil)
				Check(t, errors.New("metal: Innocent Victim"))
				Check(t, hang)
				// Here the caller would fail.
				log = append(log, name+" failed")
			}
			run()
		})
	}
	// Each is drawn once more, and only two of them.
	want := []string{
		"one deferred", "one closed", "one failed", "one deferred",
		"two deferred", "two closed", "two failed", "two deferred",
		"three failed", "three deferred",
	}
	if !slices.Equal(log, want) {
		t.Errorf("got %q\nwant %q", log, want)
	}
}

func TestCheckOutsideAScene(t *testing.T) {
	defer func(n int) { left = n }(left)
	left = redraws
	if stopped(t, hang) {
		t.Error("stopped a test that can't be drawn again")
	}
	done := Scene(t, func() { t.Error("drawn again") })
	done()
	if stopped(t, hang) {
		t.Error("stopped after the run")
	}
}

// Other panics go on.
func TestScenePanic(t *testing.T) {
	var got any
	func() {
		defer func() { got = recover() }()
		defer Scene(t, func() { t.Error("drawn again") })()
		panic("something else")
	}()
	if got != "something else" {
		t.Errorf("got %v", got)
	}
}
