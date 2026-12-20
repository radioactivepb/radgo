package vt

import "testing"

func TestColorStack(t *testing.T) {
	s, rep := newTest(20, 5)
	s.SetColors(testColors())
	bg := func() (uint32, bool) {
		o, _ := s.ColorOverrides()
		if o == nil || !o.HasBackground {
			return 0, false
		}
		return o.Background, true
	}
	// XTPUSHCOLORS / XTPOPCOLORS around a change.
	feed(s, "\x1b]11;#111111\a\x1b[#P\x1b]11;#222222\a")
	if c, _ := bg(); c != 0x222222 {
		t.Fatalf("background %06x", c)
	}
	_, gen := s.ColorOverrides()
	feed(s, "\x1b[#R")
	if string(*rep) != "\x1b[1;1#Q" {
		t.Errorf("XTREPORTCOLORS %q", *rep)
	}
	*rep = nil
	feed(s, "\x1b[#Q")
	if c, _ := bg(); c != 0x111111 {
		t.Fatalf("after pop %06x", c)
	}
	if _, g := s.ColorOverrides(); g == gen {
		t.Error("pop didn't mark the colours changed")
	}
	feed(s, "\x1b[#Q") // empty: nothing
	if c, _ := bg(); c != 0x111111 {
		t.Fatal("popping an empty stack changed colours")
	}

	// kitty's OSC 30001 / 30101, from no overrides at all.
	feed(s, "\x1b]111\a\x1b]30001\a\x1b]11;#333333\a\x1b]30101\a")
	if _, ok := bg(); ok {
		t.Error("kitty pop didn't restore the theme's background")
	}

	// Slots, and the stack's depth.
	feed(s, "\x1b]11;#444444\a\x1b[3#P\x1b]11;#555555\a")
	if len(s.colorStack) != 3 {
		t.Fatalf("stack %d deep after slot 3", len(s.colorStack))
	}
	feed(s, "\x1b[3#Q")
	if c, _ := bg(); c != 0x444444 || len(s.colorStack) != 2 {
		t.Errorf("slot 3: %06x, %d left", c, len(s.colorStack))
	}
	for i := 0; i < 15; i++ {
		feed(s, "\x1b[#P")
	}
	if len(s.colorStack) != maxColorStack {
		t.Errorf("stack grew to %d", len(s.colorStack))
	}
	feed(s, "\x1bc")
	if len(s.colorStack) != 0 {
		t.Error("RIS kept the stack")
	}
}
