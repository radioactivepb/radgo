package window

import (
	"math/rand"
	"testing"
)

// secureModel stands in for the macOS backend: windows with text input
// specs, the key window and app activation. After every change it asks
// secureInput for wantSecureInput, as cocoaBackend.updateSecureInput does,
// and counts the Enable/Disable calls like the system's global count.
type secureModel struct {
	t       *testing.T
	s       secureInput
	count   int // EnableSecureEventInput calls minus DisableSecureEventInput calls
	calls   int
	active  bool
	key     int // index of the key window, -1 for none
	specs   map[int]*TextInputSpec
	nextWin int
}

func newSecureModel(t *testing.T) *secureModel {
	m := &secureModel{t: t, active: true, key: -1, specs: map[int]*TextInputSpec{}}
	m.s.enable = func() bool { m.count++; m.calls++; return true }
	m.s.disable = func() { m.count--; m.calls++ }
	return m
}

func (m *secureModel) update() {
	m.t.Helper()
	var text *TextInputSpec
	if m.key >= 0 {
		text = m.specs[m.key]
	}
	want := wantSecureInput(m.active, m.key >= 0, text)
	m.s.set(want)
	if m.count < 0 || m.count > 1 {
		m.t.Fatalf("secure input count %d, want 0 or 1", m.count)
	}
	if (m.count == 1) != want {
		m.t.Fatalf("secure input count %d, want on=%v", m.count, want)
	}
}

func (m *secureModel) open() int {
	w := m.nextWin
	m.nextWin++
	m.specs[w] = nil
	m.update()
	return w
}

func (m *secureModel) focus(w int) { m.key = w; m.update() }

func (m *secureModel) spec(w int, s *TextInputSpec) { m.specs[w] = s; m.update() }

func (m *secureModel) setActive(on bool) {
	m.active = on
	if !on {
		m.key = -1 // AppKit has no key window while the app is inactive
	}
	m.update()
}

func (m *secureModel) closeWin(w int) {
	delete(m.specs, w)
	if m.key == w {
		m.key = -1
	}
	m.update()
}

// closeApp is cocoaBackend.close: whatever is left is released.
func (m *secureModel) closeApp() {
	m.s.set(false)
	if m.count != 0 {
		m.t.Fatalf("secure input count %d after close, want 0", m.count)
	}
}

var (
	pwSpec    = &TextInputSpec{Password: true}
	plainSpec = &TextInputSpec{}
)

func TestSecureInputFocusAndSpec(t *testing.T) {
	m := newSecureModel(t)
	a, b := m.open(), m.open()
	m.focus(a)
	m.spec(a, plainSpec)
	if m.count != 0 {
		t.Fatal("plain field turned secure input on")
	}
	m.spec(a, pwSpec)
	if m.count != 1 {
		t.Fatal("password field did not turn secure input on")
	}
	// Caret moves resend the spec: no second Enable.
	m.spec(a, &TextInputSpec{Password: true, CaretX: 10})
	if m.calls != 1 {
		t.Fatalf("%d calls after resending the spec, want 1", m.calls)
	}
	m.focus(b) // another window takes the keyboard
	if m.count != 0 {
		t.Fatal("secure input stayed on after focus moved to another window")
	}
	m.spec(b, pwSpec)
	m.spec(b, plainSpec) // spec change in the focused window
	if m.count != 0 {
		t.Fatal("secure input stayed on after the spec lost Password")
	}
	m.spec(b, pwSpec)
	m.spec(b, nil) // DisableTextInput
	if m.count != 0 {
		t.Fatal("secure input stayed on after DisableTextInput")
	}
	m.focus(a) // back to the password field that never lost its spec
	if m.count != 1 {
		t.Fatal("secure input not back on when the password window got the keyboard")
	}
	m.setActive(false)
	if m.count != 0 {
		t.Fatal("secure input stayed on with the app inactive")
	}
	m.setActive(true)
	m.focus(a)
	if m.count != 1 {
		t.Fatal("secure input not back on after reactivation")
	}
	m.closeWin(a)
	if m.count != 0 {
		t.Fatal("secure input stayed on after its window closed")
	}
	m.focus(b)
	m.spec(b, pwSpec)
	m.closeApp()
}

func TestSecureInputRandomBalanced(t *testing.T) {
	r := rand.New(rand.NewSource(61))
	for round := 0; round < 200; round++ {
		m := newSecureModel(t)
		var wins []int
		for step := 0; step < 50; step++ {
			switch op := r.Intn(6); {
			case op == 0 || len(wins) == 0:
				wins = append(wins, m.open())
			case op == 1:
				m.focus(wins[r.Intn(len(wins))])
			case op == 2:
				w := wins[r.Intn(len(wins))]
				m.spec(w, []*TextInputSpec{nil, plainSpec, pwSpec}[r.Intn(3)])
			case op == 3:
				m.setActive(!m.active)
			case op == 4:
				i := r.Intn(len(wins))
				m.closeWin(wins[i])
				wins = append(wins[:i], wins[i+1:]...)
			default:
				m.focus(-1)
			}
		}
		m.closeApp()
	}
}

func TestSecureInputSetIdempotent(t *testing.T) {
	n := 0
	s := secureInput{enable: func() bool { n++; return true }, disable: func() { n-- }}
	s.set(false) // releasing what was never held does nothing
	if n != 0 {
		t.Fatalf("count %d after set(false) with nothing held", n)
	}
	s.set(true)
	s.set(true)
	if n != 1 {
		t.Fatalf("count %d after two set(true), want 1", n)
	}
	s.set(false)
	s.set(false)
	if n != 0 {
		t.Fatalf("count %d after two set(false), want 0", n)
	}
	var nilFuncs secureInput // missing symbols: no calls, no panic
	nilFuncs.set(true)
	nilFuncs.set(false)
}

// TestSecureInputSecondWindow moves the keyboard between two windows
// that both have a password field, and to a third with a plain one.
func TestSecureInputSecondWindow(t *testing.T) {
	m := newSecureModel(t)
	a, b, c := m.open(), m.open(), m.open()
	m.spec(a, pwSpec)
	m.spec(b, pwSpec)
	m.spec(c, plainSpec)
	m.focus(a)
	m.focus(b) // password to password: held throughout, no new call
	m.focus(a)
	if m.calls != 1 {
		t.Fatalf("%d calls moving between two password windows, want 1", m.calls)
	}
	m.focus(c)
	m.focus(b)
	if m.calls != 3 {
		t.Fatalf("%d calls after plain window and back, want 3", m.calls)
	}
	m.closeWin(a) // a window without the keyboard closes: no change
	if m.count != 1 || m.calls != 3 {
		t.Fatalf("count %d, calls %d after closing a background window", m.count, m.calls)
	}
	m.closeWin(b)
	m.closeApp()
}

// TestSecureInputDeactivate covers Cmd-Tab, Cmd-H and the app changing
// the spec while it is in the background.
func TestSecureInputDeactivate(t *testing.T) {
	m := newSecureModel(t)
	a, b := m.open(), m.open()
	m.spec(a, pwSpec)
	m.focus(a)
	m.setActive(false) // Cmd-Tab or Cmd-H
	// The app keeps updating the caret while inactive: still off.
	m.spec(a, &TextInputSpec{Password: true, CaretX: 5})
	if m.count != 0 {
		t.Fatal("secure input turned on in the background")
	}
	// Even if the backend still had a key window while inactive.
	m.active, m.key = false, a
	m.update()
	m.setActive(true)
	m.focus(a)
	if m.count != 1 {
		t.Fatal("secure input not back on after reactivation")
	}
	// Reactivated into the other window: stays off.
	m.setActive(false)
	m.setActive(true)
	m.focus(b)
	if m.count != 0 {
		t.Fatal("secure input on with a window without a password field key")
	}
	m.closeApp()
}

// TestSecureInputModalLoop is the file dialog: the request is released
// before AppKit's own loop runs (no checks happen during it) and taken
// again by the first check after it.
func TestSecureInputModalLoop(t *testing.T) {
	m := newSecureModel(t)
	a := m.open()
	m.spec(a, pwSpec)
	m.focus(a)
	m.s.set(false) // before runModal
	if m.count != 0 {
		t.Fatal("secure input held during the modal loop")
	}
	m.update() // first pollState after the panel closes
	if m.count != 1 {
		t.Fatal("secure input not back on after the modal loop")
	}
	m.closeApp()
}

// TestSecureInputEnableFails: a failed Enable is not counted, so no
// Disable is sent for it, and the next check tries again.
func TestSecureInputEnableFails(t *testing.T) {
	n, ok := 0, false
	s := secureInput{
		enable: func() bool {
			if ok {
				n++
			}
			return ok
		},
		disable: func() { n-- },
	}
	s.set(true)
	if s.on {
		t.Fatal("failed enable treated as held")
	}
	s.set(false)
	if n != 0 {
		t.Fatalf("count %d after releasing a failed enable, want 0", n)
	}
	s.set(true)
	ok = true
	s.set(true) // retried
	if !s.on || n != 1 {
		t.Fatalf("retry: on %v, count %d", s.on, n)
	}
	s.set(false)
	if n != 0 {
		t.Fatalf("count %d after release, want 0", n)
	}
}
