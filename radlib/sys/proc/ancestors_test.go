package proc

import (
	"reflect"
	"testing"
	"time"
)

func TestProcAncestors(t *testing.T) {
	at := func(sec int64) time.Time { return time.Unix(sec, 0) }
	list := []Process{
		{PID: 0, PPID: 0}, // the Windows idle process is nobody's parent
		{PID: 1, PPID: 0, Start: at(1)},
		{PID: 10, PPID: 1, Start: at(10)},
		{PID: 30, PPID: 20, Start: at(30)}, // listed before its parent
		{PID: 20, PPID: 10, Start: at(20)},
		{PID: 40, PPID: 99, Start: at(40)}, // the parent has exited
		{PID: 41, PPID: 40, Start: at(41)},
		{PID: 50, PPID: 60, Start: at(50)}, // 60 is a reused PID
		{PID: 60, PPID: 1, Start: at(500)},
		{PID: 70, PPID: 1, Start: at(70)},
		{PID: 71, PPID: 70},               // unknown start: followed
		{PID: 72, PPID: 71, Start: at(5)}, // and so on from there
		{PID: 80, PPID: 81},               // a loop
		{PID: 81, PPID: 80},
		{PID: 90, PPID: 90},              // its own parent
		{PID: 95, PPID: 1, Start: at(1)}, // same clock tick as the parent
	}
	for _, c := range []struct {
		pid  int
		want []int
	}{
		{30, []int{20, 10, 1}},
		{1, nil},
		{0, nil},
		{40, nil},
		{41, []int{40}},
		{50, nil},
		{72, []int{71, 70, 1}},
		{80, []int{81}},
		{90, nil},
		{95, []int{1}},
		{1234, nil},
		{99, nil}, // not listed, though named as a parent
	} {
		var got []int
		for _, p := range Ancestors(list, c.pid) {
			got = append(got, p.PID)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Ancestors(%d) = %v, want %v", c.pid, got, c.want)
		}
		// Each of them has pid among its descendants.
		for _, a := range got {
			found := false
			for _, d := range Descendants(list, a) {
				found = found || d.PID == c.pid
			}
			if !found {
				t.Errorf("Descendants(%d) lacks %d", a, c.pid)
			}
		}
	}
	if got := Ancestors(nil, 1); got != nil {
		t.Errorf("Ancestors(nil) = %v", got)
	}
}
