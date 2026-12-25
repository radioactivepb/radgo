//go:build linux

package volume

import (
	"context"
	"errors"
	"maps"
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

	powerOff string // the error PowerOff answers with, under udName+".Error."
}

// setMounts sets where the block named name is mounted.
func (f *volumeFakeUDisks) setMounts(name string, points ...string) {
	v := []any{}
	for _, p := range points {
		v = append(v, append([]byte(p), 0))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objs["/org/freedesktop/UDisks2/block_devices/"+name][udFS]["MountPoints"] = dbus.Variant{Sig: "aay", Value: v}
}

func (f *volumeFakeUDisks) mounts(name string) []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objs["/org/freedesktop/UDisks2/block_devices/"+name][udFS]["MountPoints"].(dbus.Variant).Value.([]any)
}

// volumeDevs are the fake's device files and numbers, by block object.
var volumeDevs = map[string]struct {
	file         string
	major, minor uint64
}{
	"sdb": {"/dev/sdb", 8, 16}, "sdb1": {"/dev/sdb1", 8, 17}, "sdb2": {"/dev/sdb2", 8, 18},
	"sdb3": {"/dev/sdb3", 8, 19}, "dm_2d0": {"/dev/dm-0", 253, 0}, "sda1": {"/dev/sda1", 8, 1},
	"loop0": {"/dev/loop0", 7, 0}, "sdc1": {"/dev/sdc1", 8, 33},
}

// volumeHolder puts name in the holders of the block device dev
// ("major:minor") under sysBlockDir, as the kernel does.
func volumeHolder(t *testing.T, dev, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(sysBlockDir, dev, "holders", name), 0o755); err != nil {
		t.Fatal(err)
	}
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
	// No real holders or swap areas.
	oldBlock, oldSwaps := sysBlockDir, swapsPath
	sysBlockDir = t.TempDir()
	swapsPath = filepath.Join(sysBlockDir, "swaps")
	t.Cleanup(func() { sysBlockDir, swapsPath = oldBlock, oldSwaps })
	// The unlocked partition is held by its cleartext device.
	volumeHolder(t, "8:18", "dm-0")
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
	for p, ifs := range f.objs {
		if b, ok := ifs[udBlock]; ok {
			d := volumeDevs[p[strings.LastIndexByte(p, '/')+1:]]
			b["Device"] = dbus.Variant{Sig: "ay", Value: append([]byte(d.file), 0)}
			b["DeviceNumber"] = dbus.Variant{Sig: "t", Value: d.major<<8 | d.minor}
		}
	}
	f.powerOff = "NotAuthorized"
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
			f.mu.Lock()
			defer f.mu.Unlock()
			out := map[string]any{}
			for p, ifs := range f.objs {
				m := map[string]any{}
				for i, props := range ifs {
					m[i] = maps.Clone(props)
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
		if _, ok := ifs[udFS]; ok {
			c.Export(p, udFS, &dbus.Interface{
				Methods: map[string]dbus.Method{
					"Mount": {In: "a{sv}", Out: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
						f.record("mount " + name + " " + opts(a))
						switch {
						case name == "sdc1":
							return nil, &dbus.CallError{Name: udName + ".Error.NotAuthorizedCanObtain", Message: "no"}
						case len(f.mounts(name)) > 0:
							return nil, &dbus.CallError{Name: udName + ".Error.AlreadyMounted", Message: "mounted"}
						}
						return []any{"/run/media/ann/" + name}, nil
					}},
					"Unmount": {In: "a{sv}", Call: func(_ *dbus.Message, a []any) ([]any, error) {
						f.record("unmount " + name + " " + opts(a))
						switch {
						case name == "sda1" && opts(a) != "force":
							return nil, &dbus.CallError{Name: udName + ".Error.DeviceBusy", Message: "busy"}
						case len(f.mounts(name)) == 0:
							return nil, &dbus.CallError{Name: udName + ".Error.NotMounted", Message: "not mounted"}
						}
						// One call ends one mount.
						var rest []string
						for _, v := range f.mounts(name)[1:] {
							rest = append(rest, trimNUL(v.([]byte)))
						}
						f.setMounts(name, rest...)
						return nil, nil
					}},
				},
				Props: map[string]dbus.Prop{"MountPoints": {Sig: "aay", Get: func() any { return f.mounts(name) }}},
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
					f.mu.Lock()
					defer f.mu.Unlock()
					return nil, &dbus.CallError{Name: udName + ".Error." + f.powerOff, Message: "no"}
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

// TestVolumeUDisksEjectTwiceMounted: one Unmount ends one mount, so
// Eject calls it until the file system is mounted nowhere.
func TestVolumeUDisksEjectTwiceMounted(t *testing.T) {
	f := volumeStartUDisks(t, false)
	f.setMounts("sdb1", "/run/media/ann/STICK", "/srv/stick")
	if err := Eject(volumeCtx(t), "/dev/sdb1", nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"unmount dm_2d0 ", "unmount sdb1 ", "unmount sdb1 ", "lock sdb2 ", "poweroff USB "}
	if got := f.took(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %q", got)
	}
}

// TestVolumeUDisksUnmountTwiceMounted: Unmount leaves the file system
// mounted nowhere.
func TestVolumeUDisksUnmountTwiceMounted(t *testing.T) {
	f := volumeStartUDisks(t, false)
	f.setMounts("sdb1", "/run/media/ann/STICK", "/srv/stick")
	if err := Unmount(volumeCtx(t), "/dev/sdb1", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.mounts("sdb1"); len(got) != 0 {
		t.Errorf("still mounted: %d places", len(got))
	}
	if got := f.took(); !reflect.DeepEqual(got, []string{"unmount sdb1 ", "unmount sdb1 "}) {
		t.Errorf("calls %q", got)
	}
}

// TestVolumeUDisksEjectInUse: swap, LVM or RAID on the drive keeps it in
// use, which Eject says before it changes anything.
func TestVolumeUDisksEjectInUse(t *testing.T) {
	for name, use := range map[string]func(t *testing.T){
		"LVM on a partition":       func(t *testing.T) { volumeHolder(t, "8:19", "dm-5") },
		"RAID on the whole drive":  func(t *testing.T) { volumeHolder(t, "8:16", "md0") },
		"LVM inside the encrypted": func(t *testing.T) { volumeHolder(t, "253:0", "dm-1") },
		"swap": func(t *testing.T) {
			s := "Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n/dev/sdb3 partition\t1048572\t0\t-2\n"
			if err := os.WriteFile(swapsPath, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := volumeStartUDisks(t, true)
			use(t)
			for _, opt := range []*Options{nil, {Force: true}} {
				if err := Eject(volumeCtx(t), "/dev/sdb1", opt); !errors.Is(err, ErrBusy) {
					t.Errorf("Eject(%v) = %v, want ErrBusy", opt, err)
				}
			}
			if got := f.took(); len(got) != 0 {
				t.Errorf("calls %q", got)
			}
		})
	}
}

// TestVolumeUDisksEjectPowerOff: a drive that says it is busy is not safe
// to unplug; one that cannot or may not be powered off is.
func TestVolumeUDisksEjectPowerOff(t *testing.T) {
	for name, want := range map[string]error{
		"DeviceBusy":    ErrBusy,
		"NotSupported":  nil,
		"Failed":        nil,
		"NotAuthorized": nil,
	} {
		f := volumeStartUDisks(t, false)
		f.mu.Lock()
		f.powerOff = name
		f.mu.Unlock()
		if err := Eject(volumeCtx(t), "/dev/sdb1", nil); !errors.Is(err, want) {
			t.Errorf("PowerOff answering %s: Eject = %v, want %v", name, err, want)
		}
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
