//go:build linux

package volume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// volumeFakeUDisks is a UDisks2 on a private system bus with a USB
// stick (sdb: a mounted partition and an unlocked, mounted encrypted
// one), an internal disk whose file system is busy, a loop device and
// a disk that refuses everything.
type volumeFakeUDisks struct {
	mu    sync.Mutex
	calls []string
	objs  map[string]map[string]map[string]any
	devs  map[string]string // device path → block object name
}

func (f *volumeFakeUDisks) record(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *volumeFakeUDisks) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func volumeStartUDisks(t *testing.T, ejectable bool) *volumeFakeUDisks {
	t.Helper()
	testutil.StartBus(t, testutil.SystemBusEnv)
	c, err := dbus.SystemClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	const base = "/org/freedesktop/UDisks2/"
	o := func(p string) dbus.Variant { return dbus.Variant{Sig: "o", Value: p} }
	mps := func(ps ...string) dbus.Variant {
		v := []any{}
		for _, p := range ps {
			v = append(v, append([]byte(p), 0))
		}
		return dbus.Variant{Sig: "aay", Value: v}
	}
	usb, ssd := base+"drives/USB", base+"drives/SSD"
	blk := func(n string) string { return base + "block_devices/" + n }
	f := &volumeFakeUDisks{objs: map[string]map[string]map[string]any{
		usb:        {udDrive: {"Ejectable": ejectable, "MediaAvailable": true, "CanPowerOff": true}},
		ssd:        {udDrive: {"Ejectable": false, "MediaAvailable": true, "CanPowerOff": false}},
		blk("sdb"): {udBlock: {"Drive": o(usb), "CryptoBackingDevice": o("/")}},
		blk("sdb1"): {udBlock: {"Drive": o(usb), "CryptoBackingDevice": o("/")},
			udFS: {"MountPoints": mps("/run/media/ann/STICK")}},
		blk("sdb2"): {udBlock: {"Drive": o(usb), "CryptoBackingDevice": o("/")},
			udEncrypted: {"CleartextDevice": o(blk("dm_2d0"))}},
		blk("sdb3"): {udBlock: {"Drive": o(usb), "CryptoBackingDevice": o("/")},
			udFS: {"MountPoints": mps()}},
		blk("dm_2d0"): {udBlock: {"Drive": o("/"), "CryptoBackingDevice": o(blk("sdb2"))},
			udFS: {"MountPoints": mps("/run/media/ann/SECRET")}},
		blk("sda1"): {udBlock: {"Drive": o(ssd), "CryptoBackingDevice": o("/")},
			udFS: {"MountPoints": mps("/home")}},
		blk("loop0"): {udBlock: {"Drive": o("/"), "CryptoBackingDevice": o("/")},
			udFS: {"MountPoints": mps()}},
		blk("sdc1"): {udBlock: {"Drive": o("/"), "CryptoBackingDevice": o("/")},
			udFS: {"MountPoints": mps()}},
	}}
	f.devs = map[string]string{"/dev/sdb": "sdb", "/dev/sdb1": "sdb1", "/dev/sdb2": "sdb2", "/dev/sdb3": "sdb3",
		"/dev/mapper/luks-1": "dm_2d0", "/dev/sda1": "sda1", "/dev/loop0": "loop0", "/dev/sdc1": "sdc1"}
	c.Export(base+"Manager", udManager, &dbus.Interface{Methods: map[string]dbus.Method{
		"ResolveDevice": {In: "a{sv}a{sv}", Out: "ao", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			spec, _ := a[0].(map[string]any)
			p, _ := spec["path"].(string)
			f.mu.Lock()
			n, ok := f.devs[p]
			f.mu.Unlock()
			if ok {
				return []any{[]string{blk(n)}}, nil
			}
			return []any{[]string{}}, nil
		}},
	}})
	c.Export(strings.TrimSuffix(base, "/"), "org.freedesktop.DBus.ObjectManager", &dbus.Interface{Methods: map[string]dbus.Method{
		"GetManagedObjects": {Out: "a{oa{sa{sv}}}", Call: func(*dbus.Message, []any) ([]any, error) {
			out := map[string]any{}
			for p, ifs := range f.objs {
				m := map[string]any{}
				for i, props := range ifs {
					m[i] = props
				}
				out[p] = m
			}
			return []any{out}, nil
		}},
	}})
	opts := func(a []any) string {
		m, _ := a[0].(map[string]any)
		var s []string
		for _, k := range []string{"auth.no_user_interaction", "force"} {
			if m[k] == true {
				s = append(s, k)
			}
		}
		return strings.Join(s, ",")
	}
	for p, ifs := range f.objs {
		name := p[strings.LastIndexByte(p, '/')+1:]
		if props, ok := ifs[udFS]; ok {
			mp := props["MountPoints"].(dbus.Variant).Value
			c.Export(p, udFS, &dbus.Interface{
				Methods: map[string]dbus.Method{
					"Mount": {In: "a{sv}", Out: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
						f.record("mount " + name + " " + opts(a))
						switch {
						case name == "sdc1":
							return nil, &dbus.CallError{Name: udName + ".Error.NotAuthorizedCanObtain", Message: "no"}
						case len(mp.([]any)) > 0:
							return nil, &dbus.CallError{Name: udName + ".Error.AlreadyMounted", Message: "mounted"}
						}
						return []any{"/run/media/ann/" + name}, nil
					}},
					"Unmount": {In: "a{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
						f.record("unmount " + name + " " + opts(a))
						switch {
						case name == "sda1" && opts(a) != "force":
							return nil, &dbus.CallError{Name: udName + ".Error.DeviceBusy", Message: "busy"}
						case len(mp.([]any)) == 0:
							return nil, &dbus.CallError{Name: udName + ".Error.NotMounted", Message: "not mounted"}
						}
						return nil, nil
					}},
				},
				Props: map[string]dbus.Prop{"MountPoints": {Sig: "aay", Get: func() any { return mp }}},
			})
		}
		if _, ok := ifs[udEncrypted]; ok {
			c.Export(p, udEncrypted, &dbus.Interface{Methods: map[string]dbus.Method{
				"Lock": {In: "a{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
					f.record("lock " + name + " " + opts(a))
					return nil, nil
				}},
			}})
		}
		if _, ok := ifs[udDrive]; ok {
			c.Export(p, udDrive, &dbus.Interface{Methods: map[string]dbus.Method{
				"Eject": {In: "a{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
					f.record("eject " + name + " " + opts(a))
					return nil, nil
				}},
				"PowerOff": {In: "a{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
					f.record("poweroff " + name + " " + opts(a))
					return nil, &dbus.CallError{Name: udName + ".Error.NotAuthorized", Message: "no"}
				}},
			}})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.RequestName(ctx, udName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return f
}

func volumeCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	t.Cleanup(cancel)
	return ctx
}

func TestVolumeUDisksMount(t *testing.T) {
	f := volumeStartUDisks(t, true)
	ctx := volumeCtx(t)
	if mp, err := Mount(ctx, "/dev/sdb3", nil); err != nil || mp != "/run/media/ann/sdb3" {
		t.Errorf("Mount sdb3: %q %v", mp, err)
	}
	if mp, err := Mount(ctx, "/dev/sdb1", &Options{NoAuthPrompt: true}); err != nil || mp != "/run/media/ann/STICK" {
		t.Errorf("Mount sdb1 (mounted): %q %v", mp, err)
	}
	if _, err := Mount(ctx, "/dev/sdc1", nil); !errors.Is(err, ErrNotAuthorized) || !strings.HasPrefix(err.Error(), "volume: mount /dev/sdc1: ") {
		t.Errorf("Mount sdc1: %v", err)
	}
	if _, err := Mount(ctx, "/dev/nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Mount nope: %v", err)
	}
	if _, err := Mount(ctx, "/dev/sdb", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Mount sdb (no file system): %v", err)
	}
	want := []string{"mount sdb3 ", "mount sdb1 auth.no_user_interaction", "mount sdc1 "}
	if got := f.took(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q", got)
	}
}

func TestVolumeUDisksUnmount(t *testing.T) {
	f := volumeStartUDisks(t, true)
	ctx := volumeCtx(t)
	if err := Unmount(ctx, "/dev/sdb1", nil); err != nil {
		t.Error(err)
	}
	if err := Unmount(ctx, "/dev/sda1", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	var ce *dbus.CallError
	if err := Unmount(ctx, "/dev/sda1", nil); !errors.As(err, &ce) || ce.Name != udName+".Error.DeviceBusy" {
		t.Errorf("busy keeps the service's error: %v", err)
	}
	if err := Unmount(ctx, "/dev/sda1", &Options{Force: true}); err != nil {
		t.Errorf("force: %v", err)
	}
	if err := Unmount(ctx, "/dev/loop0", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("not mounted: %v", err)
	}
	if err := Unmount(ctx, "", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty: %v", err)
	}
	want := []string{"unmount sdb1 ", "unmount sda1 ", "unmount sda1 ", "unmount sda1 force", "unmount loop0 "}
	if got := f.took(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q", got)
	}
}

func TestVolumeUDisksEject(t *testing.T) {
	for _, ejectable := range []bool{true, false} {
		f := volumeStartUDisks(t, ejectable)
		ctx := volumeCtx(t)
		// Through the cleartext device of the encrypted partition.
		if err := Eject(ctx, "/dev/mapper/luks-1", &Options{Force: true}); err != nil {
			t.Fatal(err)
		}
		want := []string{"unmount dm_2d0 force", "unmount sdb1 force", "lock sdb2 "}
		if ejectable {
			want = append(want, "eject USB ")
		}
		want = append(want, "poweroff USB ")
		if got := f.took(); !reflect.DeepEqual(got, want) {
			t.Errorf("ejectable %v: calls %q", ejectable, got)
		}
	}
	f := volumeStartUDisks(t, true)
	ctx := volumeCtx(t)
	if err := Eject(ctx, "/dev/loop0", nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("loop: %v", err)
	}
	if err := Eject(ctx, "/dev/sda1", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	if got := f.took(); !reflect.DeepEqual(got, []string{"unmount sda1 "}) {
		t.Errorf("calls %q", got)
	}
}

func TestVolumeUDisksMissing(t *testing.T) {
	testutil.StartBus(t, testutil.SystemBusEnv) // with no UDisks2
	ctx := volumeCtx(t)
	if _, err := Mount(ctx, "/dev/sdb1", nil); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Mount: %v", err)
	}
	if err := Eject(ctx, "/dev/sdb1", nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Eject: %v", err)
	}
	t.Setenv(testutil.SystemBusEnv, "unix:path=/nonexistent/radlib-volume-bus")
	if err := Unmount(ctx, "/dev/sdb1", nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Unmount without a bus: %v", err)
	}
}

func TestVolumeUDisksErrors(t *testing.T) {
	for name, want := range map[string]error{
		udName + ".Error.NotAuthorized":           ErrNotAuthorized,
		udName + ".Error.NotAuthorizedCanObtain":  ErrNotAuthorized,
		udName + ".Error.NotAuthorizedDismissed":  ErrNotAuthorized,
		udName + ".Error.Cancelled":               ErrNotAuthorized, // the user closed the password dialog
		"org.freedesktop.DBus.Error.AccessDenied": ErrNotAuthorized,
		udName + ".Error.DeviceBusy":              ErrBusy,
		udName + ".Error.NotMounted":              ErrNotFound,
		dbus.ErrNameServiceUnknown:                ErrUnsupported,
		udName + ".Error.Failed":                  nil,
		"org.freedesktop.DBus.Error.InvalidArgs":  nil,
	} {
		ce := &dbus.CallError{Name: name, Message: "m"}
		err := udError(ce)
		if !errors.Is(err, ce) {
			t.Errorf("%s: %v does not wrap the call error", name, err)
		}
		for _, s := range []error{ErrNotAuthorized, ErrBusy, ErrNotFound, ErrUnsupported} {
			if errors.Is(err, s) != (s == want) {
				t.Errorf("%s: errors.Is(%v, %v) = %v", name, err, s, !(s == want))
			}
		}
	}
}

// TestVolumeUDisksOwnLink: UDisks2 2.10 does not know a link to a device
// that udev did not make (seen: ResolveDevice answers nothing), so the
// link is followed.
func TestVolumeUDisksOwnLink(t *testing.T) {
	f := volumeStartUDisks(t, false)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(dir, "sdb1"), filepath.Join(dir, "link")
	if err := os.WriteFile(real, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.devs[real] = "sdb3"
	f.mu.Unlock()
	if mp, err := Mount(volumeCtx(t), link, nil); err != nil || mp != "/run/media/ann/sdb3" {
		t.Errorf("Mount(link) = %q, %v", mp, err)
	}
	if _, err := Mount(volumeCtx(t), filepath.Join(dir, "none"), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Mount(missing) = %v", err)
	}
}
