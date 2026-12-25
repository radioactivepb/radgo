package window

import (
	"runtime"
	"testing"
)

func TestOptionAsAltActs(t *testing.T) {
	us := func() bool { return true }
	other := func() bool { return false }
	for _, c := range []struct {
		o           OptionAsAlt
		left, right bool
		us          func() bool
		want        bool
	}{
		{OptionAsAltNone, true, true, us, false},
		{OptionAsAltLeft, true, false, other, true},
		{OptionAsAltLeft, false, true, other, false},
		{OptionAsAltLeft, true, true, other, true},
		{OptionAsAltRight, true, false, other, false},
		{OptionAsAltRight, false, true, other, true},
		{OptionAsAltBoth, false, true, other, true},
		{OptionAsAltBoth, false, false, other, false},
		{OptionAsAltAuto, true, false, us, true},
		{OptionAsAltAuto, true, false, other, false},
		{OptionAsAlt(99), true, true, us, false},
	} {
		if got := c.o.acts(c.left, c.right, c.us); got != c.want {
			t.Errorf("%d with left %v right %v us %v: %v", c.o, c.left, c.right, c.us(), got)
		}
	}
	for id, want := range map[string]bool{
		"com.apple.keylayout.US": true, "com.apple.keylayout.ABC": true,
		"com.apple.keylayout.German": false, "com.apple.keylayout.British": false, "": false,
	} {
		if usLayoutID(id) != want {
			t.Errorf("usLayoutID(%q) = %v", id, !want)
		}
	}
}

func TestSetOptionAsAlt(t *testing.T) {
	a := &App{be: &fakeBackend{}}
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	mac := runtime.GOOS == "darwin"
	if got := w.SetOptionAsAlt(OptionAsAltBoth); got != mac || (w.optionAsAlt == OptionAsAltBoth) != mac {
		t.Errorf("SetOptionAsAlt = %v, stored %d", got, w.optionAsAlt)
	}
	w.Close()
	if w.SetOptionAsAlt(OptionAsAltNone) {
		t.Error("a closed window took it")
	}
}
