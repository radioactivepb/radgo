package ppmdopt

import "testing"

func TestResolveAllocates(t *testing.T) {
	for _, o := range []Options{{}, {Level: 9}, {Level: 3, Order: 8, MemSize: 1 << 20}, {Level: 10}, {Order: 1}} {
		if n := testing.AllocsPerRun(100, func() { Resolve(o) }); n != 0 {
			t.Errorf("%+v: %v allocations", o, n)
		}
	}
}

func TestResolve(t *testing.T) {
	if o, m, err := Resolve(Options{}); err != nil || o != 6 || m != 16<<20 {
		t.Errorf("default: %d %d %v", o, m, err)
	}
	if _, _, err := Resolve(Options{Level: 10}); err == nil {
		t.Error("level 10 accepted")
	}
	if _, _, err := Resolve(Options{Order: 65}); err != ErrProps {
		t.Errorf("order 65: %v", err)
	}
	if _, _, err := Resolve(Options{MemSize: 100}); err != ErrProps {
		t.Errorf("mem 100: %v", err)
	}
}
