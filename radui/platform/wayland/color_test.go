//go:build unix

package wayland_test

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func TestColorWire(t *testing.T) {
	p := newWirePair(t)
	m, s := &wayland.ColorManager{}, &wayland.Surface{}
	p.reg(&m.Proxy, m)
	p.reg(&s.Proxy, s)
	var log []string
	note := func(name string) func(uint32) {
		return func(v uint32) { log = append(log, fmt.Sprint(name, " ", v)) }
	}
	check := func(want ...string) {
		t.Helper()
		if !slices.Equal(log, want) {
			t.Errorf("events: %q, want %q", log, want)
		}
		log = nil
	}
	can := func() {
		p.event(m.ID(), 0, words(0))
		p.event(m.ID(), 1, words(5))
		p.event(m.ID(), 2, words(11))
		p.event(m.ID(), 3, words(6))
		p.event(m.ID(), 4, nil)
	}
	can() // without callbacks
	m.OnIntent, m.OnFeature, m.OnTransfer, m.OnPrimaries = note("intent"), note("feature"), note("transfer"), note("primaries")
	m.OnDone = func() { log = append(log, "done") }
	can()
	check("intent 0", "feature 5", "transfer 11", "primaries 6", "done")

	o, err := m.GetSurface(s)
	noErr(t, err)
	p.expect("get_surface", m.ID(), 2, o.ID(), s.ID())
	f, err := m.GetFeedback(s)
	noErr(t, err)
	p.expect("get_surface_feedback", m.ID(), 3, f.ID(), s.ID())
	p.event(f.ID(), 0, words(7))
	f.OnChanged = func() { log = append(log, "changed") }
	p.event(f.ID(), 0, words(7))
	check("changed")

	c, err := m.CreateParams()
	noErr(t, err)
	p.expect("create_parametric_creator", m.ID(), 5, c.ID())
	noErr(t, c.SetTransfer(wayland.ColorTransferPQ))
	p.expect("set_tf_named", c.ID(), 1, uint32(11))
	noErr(t, c.SetPrimaries(wayland.ColorPrimaries2020))
	p.expect("set_primaries_named", c.ID(), 3, uint32(6))
	noErr(t, c.SetMasteringPrimaries([8]int32{1, 2, 3, 4, 5, 6, 7, -8}))
	p.expect("set_mastering_display_primaries", c.ID(), 6, int32(1), int32(2), int32(3), int32(4), int32(5), int32(6), int32(7), int32(-8))
	noErr(t, c.SetMasteringLuminance(50, 600))
	p.expect("set_mastering_luminance", c.ID(), 7, uint32(50), uint32(600))
	noErr(t, c.SetMaxCLL(600))
	p.expect("set_max_cll", c.ID(), 8, uint32(600))
	d, err := c.Create()
	noErr(t, err)
	p.expect("create", c.ID(), 0, d.ID())
	failed := append(words(1, 4), "why\x00"...)
	p.event(d.ID(), 0, failed)
	p.event(d.ID(), 1, words(9))
	d.OnFailed = func(cause uint32, message string) { log = append(log, fmt.Sprint("failed ", cause, " ", message)) }
	d.OnReady = func() { log = append(log, "ready") }
	p.event(d.ID(), 0, failed)
	p.event(d.ID(), 1, words(9))
	check("failed 1 why", "ready")
	noErr(t, o.SetImageDescription(d, wayland.ColorPerceptual))
	p.expect("set_image_description", o.ID(), 1, d.ID(), uint32(0))
	noErr(t, o.UnsetImageDescription())
	p.expect("unset_image_description", o.ID(), 2)

	q, err := f.GetPreferred()
	noErr(t, err)
	p.expect("get_preferred_parametric", f.ID(), 2, q.ID())
	for _, heard := range []bool{false, true} {
		i, err := q.GetInformation()
		noErr(t, err)
		p.expect("get_information", q.ID(), 1, i.ID())
		if heard {
			i.OnTransfer, i.OnPrimaries = note("transfer"), note("primaries")
			i.OnLuminances = func(low, high, white uint32) { log = append(log, fmt.Sprint("light ", low, high, white)) }
			i.OnTargetLuminance = func(low, high uint32) { log = append(log, fmt.Sprint("target ", low, high)) }
			i.OnDone = func() { log = append(log, "done") }
		}
		file, err := os.Open(os.DevNull)
		noErr(t, err)
		p.eventFD(i.ID(), 1, words(16), file)
		file.Close()
		p.event(i.ID(), 2, words(1, 2, 3, 4, 5, 6, 7, 8))
		p.event(i.ID(), 3, words(1))
		p.event(i.ID(), 5, words(2))
		p.event(i.ID(), 6, words(50, 1000, 203))
		p.event(i.ID(), 8, words(40, 800))
		p.event(i.ID(), 9, words(800))
		p.event(i.ID(), 0, nil)
	}
	check("primaries 1", "transfer 2", "light 50 1000 203", "target 40 800", "done")

	noErr(t, q.Destroy())
	p.expect("description destroy", q.ID(), 0)
	noErr(t, f.Destroy())
	p.expect("feedback destroy", f.ID(), 0)
	noErr(t, o.Destroy())
	p.expect("surface destroy", o.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("destroy", m.ID(), 0)
}
