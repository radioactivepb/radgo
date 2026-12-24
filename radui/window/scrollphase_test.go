package window

import "testing"

func TestCocoaScroll(t *testing.T) {
	type ev struct {
		phase, momentum uint64
		moved           bool
		end, mom, rep   bool
	}
	for name, events := range map[string][]ev{
		"wheel": {{moved: true, rep: true}, {}},
		"a gesture and the system's momentum": {
			{phase: nsPhaseMayBegin},
			{phase: nsPhaseBegan, moved: true, rep: true},
			{phase: nsPhaseChanged, moved: true, rep: true},
			{phase: nsPhaseEnded, end: true, mom: true, rep: true},
			{momentum: nsPhaseBegan, moved: true, mom: true, rep: true},
			{momentum: nsPhaseChanged, moved: true, mom: true, rep: true},
			{momentum: nsPhaseEnded, mom: true}, // the momentum's end is not the fingers'
			{phase: nsPhaseEnded},               // nor is there a second End
		},
		"fingers that only rest": {{phase: nsPhaseMayBegin}, {phase: nsPhaseCancelled}},
		"a gesture without a delta": {
			{phase: nsPhaseBegan}, {phase: nsPhaseEnded},
		},
		"cancelled": {
			{phase: nsPhaseBegan, moved: true, rep: true},
			{phase: nsPhaseCancelled, end: true, mom: true, rep: true},
		},
		"the only delta on the end": {{phase: nsPhaseEnded, moved: true, end: true, mom: true, rep: true}},
	} {
		var fingers bool
		for i, e := range events {
			end, mom, rep := cocoaScroll(e.phase, e.momentum, e.moved, &fingers)
			if rep != e.rep || rep && (end != e.end || mom != e.mom) {
				t.Errorf("%s, event %d: end %v, momentum %v, report %v; want %v, %v, %v", name, i, end, mom, rep, e.end, e.mom, e.rep)
			}
		}
	}
}
