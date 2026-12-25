//go:build unix && !darwin

package appctl

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	kwinName      = "org.kde.KWin"
	kwinScripting = "org.kde.kwin.Scripting"
	kwinPath      = "/Scripting"

	replyPath  = "/org/radgo/appctl"
	replyIface = "org.radgo.Appctl"

	// lateWindows is how long the script waits for windows that are not
	// there yet.
	lateWindows = 1500 * time.Millisecond
)

// The KWin script. It calls back over D-Bus: "Ran" once it has looked at
// the windows there are, "Raised" for each it brought to the front. The
// names differ between Plasma 5 and 6.
const kwinScript = `const service = %q;
const token = %q;
const pid = %d;
function tell(member) {
	callDBus(service, "` + replyPath + `", "` + replyIface + `", member, token);
}
function raise(w) {
	if (!w || w.pid !== pid || !w.normalWindow) return;
	w.minimized = false;
	if (workspace.windowList) workspace.activeWindow = w; else workspace.activeClient = w;
	tell("Raised");
}
(workspace.windowAdded || workspace.clientAdded).connect(raise);
(workspace.windowList ? workspace.windowList() : workspace.clientList()).forEach(raise);
tell("Ran");
`

func askQuit(context.Context, int) error {
	// Nothing asks a program to quit short of SIGTERM, which ends one that
	// does not catch it: sys/proc.EndTree sends that.
	return fmt.Errorf("appctl: asking a program to quit on this system: %w", errors.ErrUnsupported)
}

func bringToFront(ctx context.Context, pid int) error {
	fail := func(err error) error {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("appctl: bring process %d to the front: %w", pid, err)
	}
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return fail(fmt.Errorf("no session bus (%w): %w", errors.ErrUnsupported, err))
	}
	defer bus.Close()
	if has, err := bus.NameHasOwner(ctx, kwinName); err != nil {
		return fail(err)
	} else if !has {
		return fail(fmt.Errorf("this desktop has no KWin: %w", errors.ErrUnsupported))
	}

	// A name of its own for each call, so that two callers do not unload
	// each other's script.
	token := strings.ToLower(rand.Text())
	plugin := "radgo-appctl-" + token
	ran, raised := make(chan struct{}, 1), make(chan struct{}, 1)
	heard := func(ch chan struct{}) dbus.Method {
		return dbus.Method{In: "s", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			if args[0] == token {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
			return nil, nil
		}}
	}
	bus.Export(replyPath, replyIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"Ran": heard(ran), "Raised": heard(raised),
	}})

	f, err := os.CreateTemp(scriptDir(), plugin+"-*.js")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(f.Name())
	_, err = fmt.Fprintf(f, kwinScript, bus.Name(), token, pid)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail(err)
	}

	// Unload even when ctx has ended, and even when the load call itself
	// was cut off: KWin takes the calls in order.
	defer func() {
		uctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		bus.Call(uctx, kwinName, kwinPath, kwinScripting, "unloadScript", "s", plugin)
	}()
	out, err := bus.Call(ctx, kwinName, kwinPath, kwinScripting, "loadScript", "ss", f.Name(), plugin)
	if err != nil {
		return fail(err)
	}
	if len(out) == 1 {
		if id, ok := out[0].(int32); ok && id < 0 {
			return fail(errors.New("KWin did not load the script"))
		}
	}
	if _, err := bus.Call(ctx, kwinName, kwinPath, kwinScripting, "start", ""); err != nil {
		return fail(err)
	}

	wait := time.NewTimer(lateWindows)
	defer wait.Stop()
	var didRun, didRaise bool
	for {
		select {
		case <-ran:
			didRun = true
		case <-raised:
			didRaise = true
		case <-ctx.Done():
			if didRaise {
				return nil
			}
			return fail(ctx.Err())
		case <-wait.C:
			// Both channels may still hold what came with the timer.
			didRaise = didRaise || len(raised) > 0
			switch {
			case didRaise:
				return nil
			case didRun || len(ran) > 0:
				return fail(ErrNoApp)
			}
			return fail(errors.New("KWin did not run the script"))
		}
	}
}

// scriptDir is a folder KWin can read the script in: the user's runtime
// folder, or in a Flatpak sandbox the part of it that has the same path
// outside.
func scriptDir() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if id := os.Getenv("FLATPAK_ID"); id != "" && dir != "" {
		if app := filepath.Join(dir, "app", id); isDir(app) {
			return app
		}
	}
	if isDir(dir) {
		return dir
	}
	return os.TempDir()
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
