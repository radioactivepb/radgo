package power

import "testing"

func TestStateStringOutOfRange(t *testing.T) {
	for s, want := range map[State]string{-1: "State(-1)", NotCharging: "not charging", 5: "State(5)"} {
		if got := s.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", int(s), got, want)
		}
	}
}
