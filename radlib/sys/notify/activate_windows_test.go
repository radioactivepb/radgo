//go:build windows

package notify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func init() { activationChild = coldStart }

// handOverID starts the app IDs for which coldStart hands its click to a
// running copy, in the order Example_startOnClick shows.
const handOverID = "radlib.test.handover."

// handOverDir keeps the lock beside the answer: instance.Start, which the
// example uses, would leave its lock file in the user's own folder.
func handOverDir(out string) *instance.Options {
	return &instance.Options{Dir: filepath.Dir(out)}
}

// useTestProgram makes StartOnClick work from the test program, which is
// in a temporary folder, and has Windows start it with the app ID and the
// file to answer in.
func useTestProgram(id, out string) (restore func()) {
	old := activationHost
	activationHost.executable = os.Executable
	activationHost.command = func(exe string) string {
		return activationCommand(exe) + ` ` + id + ` "` + out + `"`
	}
	return func() { activationHost = old }
}

// coldStart runs in the process COM starts:
// notify.test.exe --radlib-notification ID OUT -Embedding.
func coldStart() {
	id, out := os.Args[2], os.Args[3]
	useTestProgram(id, out)
	answer := func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		n, err := New(ctx, &Options{AppName: "radlib test", DesktopEntry: id, Backend: WinRT, StartOnClick: true})
		if err != nil {
			return "New: " + err.Error()
		}
		defer n.Close()
		select {
		case ev := <-n.Events():
			if strings.HasPrefix(id, handOverID) {
				n.Close()
				err := instance.Send(ctx, id, handOverDir(out), instance.NewMessage([]string{"--notification", ev.ID, ev.Action}))
				return fmt.Sprintf("handed over: %v", err == nil)
			}
			return fmt.Sprintf("%s|%s|%v|%s", ev.ID, ev.Action, ev.Closed, os.Args[len(os.Args)-1])
		case <-ctx.Done():
			return "no event"
		}
	}()
	os.WriteFile(out+".tmp", []byte(answer), 0o600)
	os.Rename(out+".tmp", out)
}

// click calls the app's class as Windows does for a click on a toast.
func click(t *testing.T, id, args string) win32.HRESULT {
	t.Helper()
	th, err := wincom.StartThread(false)
	if err != nil {
		t.Fatal(err)
	}
	defer th.Close()
	var hr win32.HRESULT
	err = th.Run(context.Background(), func() error {
		clsid := activatorCLSID(id)
		obj, err := wincom.CoCreateInstance(&clsid, &iidActivationCallback)
		if err != nil {
			return err
		}
		defer wincom.Release(obj)
		a, _ := syscall.UTF16PtrFromString(id)
		s, _ := syscall.UTF16PtrFromString(args)
		hr = wincom.Call(obj, wincom.SlotFirstMethod, uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(s)), 0, 0)
		return nil
	})
	if err != nil {
		t.Fatalf("creating the class: %v", err)
	}
	return hr
}

func TestStartOnClick(t *testing.T) {
	if privilege.Elevated() {
		t.Skip("COM ignores a user's classes for a program with administrator rights")
	}
	id := fmt.Sprintf("radlib.test.click.%d", os.Getpid())
	out := filepath.Join(t.TempDir(), "answer")
	t.Cleanup(useTestProgram(id, out))
	clsid := wincom.FormatGUID(activatorCLSID(id))
	server := classKey + clsid + `\LocalServer32`
	t.Cleanup(func() {
		if err := Unregister(id); err != nil {
			t.Error(err)
		}
		for _, k := range []string{server, classKey + clsid, aumidKey + id} {
			if _, err := win32.RegString(win32.HKEY_CURRENT_USER, k, ""); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
				t.Errorf("%s left after Unregister: %v", k, err)
			}
		}
		if base, err := os.UserCacheDir(); err != nil {
			t.Error(err)
		} else if _, err := os.Stat(filepath.Join(base, pictureFolder, id)); !os.IsNotExist(err) {
			t.Errorf("picture folder left after Unregister: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	o := &Options{AppName: "radlib test", DesktopEntry: id, Backend: WinRT, StartOnClick: true}
	n, err := New(ctx, o)
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("toasts unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if cmd, err := win32.RegString(win32.HKEY_CURRENT_USER, server, ""); err != nil || !strings.HasPrefix(cmd, `"`) || !strings.Contains(cmd, ActivationArg) {
		t.Fatalf("LocalServer32 %q, %v", cmd, err)
	}
	if v, err := win32.RegString(win32.HKEY_CURRENT_USER, aumidKey+id, "CustomActivator"); err != nil || v != clsid {
		t.Fatalf("CustomActivator %q, %v", v, err)
	}

	// While the program runs, the click arrives here.
	if hr := click(t, id, toastArgs("mail-1", "open")); hr < 0 {
		t.Fatal(hr)
	}
	select {
	case ev := <-n.Events():
		if ev != (Event{ID: "mail-1", Action: "open"}) {
			t.Fatalf("%+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no event")
	}
	// What a toast of ours cannot hold is refused.
	for _, bad := range []string{"", "x", "id=a", "id=a&action=b&c=d", "id=&action=open", toastArgs(strings.Repeat("a", maxActivationArgs), "open")} {
		if hr := click(t, id, bad); hr >= 0 {
			t.Errorf("%.20q accepted", bad)
		}
	}

	// After it has ended, Windows starts it.
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if hr := click(t, id, toastArgs("mail 2 & more", DefaultAction)); hr < 0 {
		t.Fatal(hr)
	}
	for {
		if b, err := os.ReadFile(out); err == nil {
			if got, want := string(b), "mail 2 & more|default|false|-Embedding"; got != want {
				t.Fatalf("the started program saw %q, want %q", got, want)
			}
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the started program did not answer")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Without the option, the same program takes its registration back.
	o.StartOnClick = false
	n, err = New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, server, ""); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Errorf("LocalServer32 left without StartOnClick: %v", err)
	}
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, aumidKey+id, "CustomActivator"); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Errorf("CustomActivator left without StartOnClick: %v", err)
	}
}

// TestStartOnClickHandOver: a click while the program runs but has not
// called New yet (it is still starting) makes Windows start a second
// copy. In the order Example_startOnClick shows, that copy hands the click
// over, and it is not lost.
func TestStartOnClickHandOver(t *testing.T) {
	if privilege.Elevated() {
		t.Skip("COM ignores a user's classes for a program with administrator rights")
	}
	id := fmt.Sprintf("%s%d", handOverID, os.Getpid())
	out := filepath.Join(t.TempDir(), "answer")
	t.Cleanup(useTestProgram(id, out))
	t.Cleanup(func() {
		if err := Unregister(id); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// An earlier run registered the program.
	n, err := New(ctx, &Options{AppName: "radlib test", DesktopEntry: id, Backend: WinRT, StartOnClick: true})
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("toasts unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	n.Close()
	// This run has its lock and no notifier.
	inst, err := instance.Lock(id, handOverDir(out))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	if hr := click(t, id, toastArgs("mail-3", "open")); hr < 0 {
		t.Fatal(hr)
	}
	select {
	case m := <-inst.Messages():
		m.Reply(nil)
		if want := []string{"--notification", "mail-3", "open"}; !slices.Equal(m.Args, want) {
			t.Errorf("got %q, want %q", m.Args, want)
		}
	case <-ctx.Done():
		b, _ := os.ReadFile(out)
		t.Fatalf("no message; the second copy said %q", b)
	}
	// The second copy writes its answer last; wait for it, so nothing writes to
	// the temporary folder after the test.
	for {
		if b, err := os.ReadFile(out); err == nil {
			if string(b) != "handed over: true" {
				t.Errorf("second copy: %s", b)
			}
			return
		}
		if ctx.Err() != nil {
			t.Fatal("the second copy did not answer")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestStartOnClickTemporary: a program in a temporary folder, as this one
// is, registers nothing that would outlive it.
func TestStartOnClickTemporary(t *testing.T) {
	id := fmt.Sprintf("radlib.test.temp.%d", os.Getpid())
	on, err := prepareActivator(&Options{DesktopEntry: id, StartOnClick: true})
	if on || err != nil {
		t.Fatal(on, err)
	}
	if _, err := win32.RegString(win32.HKEY_CURRENT_USER, classKey+wincom.FormatGUID(activatorCLSID(id))+`\LocalServer32`, ""); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Fatal(err)
	}
}

// TestPictures: old pictures go, new ones and other files stay, and
// Unregister's sweep removes the rest.
func TestPictures(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, pictureFolder, "org.example.Pad")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-5 * 24 * time.Hour)
	for _, n := range []string{"old.png", "new.png", "old.txt"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(n, "old") {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := removePictures(base, "org.example.Pad", time.Now().Add(-pictureLife)); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 || ents[0].Name() != "new.png" || ents[1].Name() != "old.txt" {
		t.Fatal(ents)
	}
}
