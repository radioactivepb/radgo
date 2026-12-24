package widget

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
)

// appInstanceDir points RunApp's instance lock at a short private
// directory of the test's own (socket paths are limited to about 100
// bytes, which t.TempDir can exceed).
func appInstanceDir(t *testing.T) *instance.Options {
	t.Helper()
	d, err := os.MkdirTemp("", "radui-inst")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	o := &instance.Options{Dir: d}
	old := appInstanceOptions
	appInstanceOptions = o
	t.Cleanup(func() { appInstanceOptions = old })
	return o
}

// instanceLock is instance.Lock, skipping the test where the instance
// lock is not supported.
func instanceLock(t *testing.T, id string, o *instance.Options) (*instance.Instance, error) {
	t.Helper()
	inst, err := instance.Lock(id, o)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("app/instance:", err)
	}
	return inst, err
}

// A later launch with SingleInstance hands its arguments to the running
// instance and returns instance.ErrRunning without connecting to the
// window system or calling build; SingleInstance needs an app ID.
func TestAppInstanceSecondLaunch(t *testing.T) {
	o := appInstanceDir(t)
	build := func(*Root) Widget { t.Error("build called"); return nil }
	opt := &AppOptions{SingleInstance: true}
	if err := RunApp(context.Background(), opt, build); !errors.Is(err, errNoAppID) {
		t.Fatalf("no app ID: %v", err)
	}
	opt.Window.AppID = "win.radon.radui.TestAppInstance"
	first, err := instanceLock(t, opt.Window.AppID, o)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	t.Setenv("XDG_ACTIVATION_TOKEN", "token-from-launcher")
	got := make(chan *instance.Message, 1)
	go func() {
		m := <-first.Messages()
		got <- m
		m.Reply(nil)
	}()
	err = RunApp(context.Background(), opt, build)
	if !errors.Is(err, instance.ErrRunning) || err != instance.ErrRunning {
		t.Fatalf("second launch: %v, want instance.ErrRunning", err)
	}
	select {
	case m := <-got:
		if !slices.Equal(m.Args, os.Args[1:]) || m.ActivationToken != "token-from-launcher" || m.Dir == "" {
			t.Errorf("message args %q dir %q token %q", m.Args, m.Dir, m.ActivationToken)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the running instance got no message")
	}
}

// When sending to the running copy fails, RunApp returns an error that
// does not match instance.ErrRunning, so main does not exit as if the
// running copy had its arguments.
func TestAppInstanceSendFails(t *testing.T) {
	o := appInstanceDir(t)
	opt := &AppOptions{SingleInstance: true}
	opt.Window.AppID = "win.radon.radui.TestAppInstanceSendFails"
	first, err := instanceLock(t, opt.Window.AppID, o)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	// Take the socket away, keeping the lock: nobody can be reached.
	ents, err := os.ReadDir(o.Dir)
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, e := range ents {
		if e.Type()&os.ModeSocket != 0 {
			if err := os.Remove(filepath.Join(o.Dir, e.Name())); err != nil {
				t.Fatal(err)
			}
			removed++
		}
	}
	if removed == 0 {
		t.Skip("no socket file to remove")
	}
	shortInstanceTimeout(t, time.Second)
	err = RunApp(context.Background(), opt, func(*Root) Widget { t.Error("build called"); return nil })
	if err == nil || errors.Is(err, instance.ErrRunning) {
		t.Fatalf("send failed: %v, want an error not matching instance.ErrRunning", err)
	}
}

// serveInstance runs OnOpen on the UI goroutine (in Step), replies
// after it, and keeps a reply OnOpen gave itself.
func TestAppInstanceServe(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceServe"
	inst, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := newTestRoot(t, 200, 100, NewLabel(""))
	var opened [][]string
	go serveInstance(inst, r, func(rr *Root, m *instance.Message) bool {
		if rr != r {
			t.Error("OnOpen got another Root")
		}
		opened = append(opened, m.Args) // the UI goroutine: no lock
		if string(m.Data) == "ping" {
			m.Reply([]byte("pong"))
		}
		return true // no window to raise on a test host
	})
	call := func(m instance.Message) []byte {
		t.Helper()
		type result struct {
			b   []byte
			err error
		}
		res := make(chan result, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			b, err := instance.Call(ctx, id, o, m)
			res <- result{b, err}
		}()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			r.Step(nil) // runs posted functions
			select {
			case x := <-res:
				if x.err != nil {
					t.Fatal(x.err)
				}
				return x.b
			case <-time.After(5 * time.Millisecond):
			}
		}
		t.Fatal("no reply")
		return nil
	}
	if b := call(instance.Message{Args: []string{"a.txt"}}); len(b) != 0 {
		t.Errorf("reply %q, want empty", b)
	}
	if b := call(instance.Message{Data: []byte("ping")}); string(b) != "pong" {
		t.Errorf("reply %q, want pong", b)
	}
	if len(opened) != 2 || !slices.Equal(opened[0], []string{"a.txt"}) {
		t.Errorf("OnOpen saw %q", opened)
	}
	inst.Close() // ends serveInstance
}

// A window that hangs with a message posted to it has not answered: the
// sender gets no empty reply, and takes over once the hung copy ends.
func TestAppInstanceHungUI(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceHungUI"
	inst, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := newTestRoot(t, 200, 100, NewLabel(""))
	go serveInstance(inst, r, nil) // nothing calls r.Step
	res := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res <- instance.Send(ctx, id, o, instance.NewMessage([]string{"report.txt"}))
	}()
	posted := func() int {
		r.postMu.Lock()
		defer r.postMu.Unlock()
		return len(r.posted)
	}
	for end := time.Now().Add(5 * time.Second); posted() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no message")
		}
	}
	inst.Close()
	if err := <-res; !errors.Is(err, instance.ErrNotRunning) {
		t.Errorf("Send: %v, want instance.ErrNotRunning", err)
	}
}
