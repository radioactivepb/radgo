//go:build unix && !darwin && !ios

package fontconfig

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// fakeSettings serves org.freedesktop.portal.Settings on a private bus.
// v1 serves only Read, as Settings version 1 portals do.
func fakeSettings(t *testing.T, vals map[string]any, v1 bool) {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	srv, err := dbus.SessionClientContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	read := func(m *dbus.Message, args []any) ([]any, error) {
		ns, _ := args[0].(string)
		key, _ := args[1].(string)
		if v, ok := vals[ns+"/"+key]; ok {
			return []any{v}, nil
		}
		return nil, errNotFound
	}
	methods := map[string]dbus.Method{"Read": {In: "ss", Out: "v", Call: read}}
	if !v1 {
		methods["ReadOne"] = dbus.Method{In: "ss", Out: "v", Call: read}
	}
	srv.Export(portalPath, portalIf, &dbus.Interface{Methods: methods})
	if _, err := srv.RequestName(ctx, portalName, 4); err != nil {
		t.Fatal(err)
	}
}

func TestReadDesktopPortal(t *testing.T) {
	for _, v1 := range []bool{false, true} {
		t.Run(map[bool]string{false: "ReadOne", true: "Read"}[v1], func(t *testing.T) {
			fakeSettings(t, map[string]any{
				"org.gnome.desktop.interface/font-name":           "Cantarell 11",
				"org.gnome.desktop.interface/font-antialiasing":   "grayscale",
				"org.gnome.desktop.interface/text-scaling-factor": 1.5,
			}, v1)
			ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
			defer cancel()
			d, err := ReadDesktop(ctx, &DesktopOptions{Getenv: env(map[string]string{"XDG_CURRENT_DESKTOP": "GNOME"})})
			if err != nil {
				t.Fatal(err)
			}
			if d.Source != "portal" || d.UI != (DesktopFont{"Cantarell", 11}) || d.TextScale != 1.5 ||
				d.Rendering.String() != "antialias=on rgba=none" {
				t.Errorf("ReadDesktop = %+v", d)
			}
		})
	}
}

func TestReadDesktopKDEFallsBackToPortal(t *testing.T) {
	fakeSettings(t, map[string]any{"org.kde.kdeglobals.General/fixed": "Hack,9,-1,5,50,0,0,0,0,0"}, false)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	d, err := ReadDesktop(ctx, &DesktopOptions{Getenv: env(map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:KDE", "HOME": t.TempDir()})})
	if err != nil || d.Source != "portal" || d.Monospace != (DesktopFont{"Hack", 9}) {
		t.Errorf("ReadDesktop = %+v, %v", d, err)
	}
}

func TestReadDesktopNoPortal(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv) // a bus where nobody owns the portal
	d, err := ReadDesktop(context.Background(), &DesktopOptions{Getenv: env(nil)})
	if !errors.Is(err, ErrNoDesktop) || d == nil || d.UI.Family != "" {
		t.Errorf("ReadDesktop = %+v, %v", d, err)
	}
	var ce *dbus.CallError
	if !errors.As(err, &ce) {
		t.Errorf("error does not carry the D-Bus error: %v", err)
	}
}

func TestReadDesktopNoBus(t *testing.T) {
	// IsolatedMain leaves no session bus.
	d, err := ReadDesktop(context.Background(), nil)
	if !errors.Is(err, ErrNoDesktop) || d == nil {
		t.Errorf("ReadDesktop = %+v, %v", d, err)
	}
}
