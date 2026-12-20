package power

import "testing"

// TestWakeState: one wake gives one Resumed whichever of the system's
// message and the clock jump comes first, and where the monotonic clock
// counts sleep (Windows) a clock jump alone gives none (hunt A-4).
func TestWakeState(t *testing.T) {
	type step struct {
		what string // "sleep", "resume" or "jump"
		send bool   // whether Resumed is sent
	}
	for _, c := range []struct {
		name       string
		monoSleeps bool
		steps      []step
	}{
		{"message then jump", false, []step{{"sleep", false}, {"resume", true}, {"jump", false}}},
		{"jump then message", false, []step{{"sleep", false}, {"jump", true}, {"resume", false}}},
		{"jump only", false, []step{{"jump", true}, {"jump", true}}},
		{"jump, message, then a wake without messages", false, []step{{"sleep", false}, {"jump", true}, {"resume", false}, {"jump", true}}},
		{"two wakes", false, []step{{"sleep", false}, {"jump", true}, {"resume", false}, {"sleep", false}, {"resume", true}, {"jump", false}}},
		{"windows clock step", true, []step{{"jump", false}}},
		{"windows step before message", true, []step{{"sleep", false}, {"jump", false}, {"resume", true}}},
		{"windows message without sleep", true, []step{{"resume", true}, {"resume", true}}},
	} {
		w := wakeState{monoSleeps: c.monoSleeps}
		for i, s := range c.steps {
			var got bool
			switch s.what {
			case "sleep":
				w.sleeping()
			case "resume":
				got = w.resumed()
			case "jump":
				got = w.jumped()
			}
			if got != s.send {
				t.Errorf("%s: step %d (%s) sent %v, want %v", c.name, i, s.what, got, s.send)
			}
		}
	}
}
