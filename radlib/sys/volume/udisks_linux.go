//go:build linux

package volume

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// UDisks2 names (https://storaged.org/doc/udisks2-api/latest/).
const (
	udName      = "org.freedesktop.UDisks2"
	udPath      = "/org/freedesktop/UDisks2"
	udManager   = udName + ".Manager"
	udBlock     = udName + ".Block"
	udFS        = udName + ".Filesystem"
	udDrive     = udName + ".Drive"
	udEncrypted = udName + ".Encrypted"
)

// udisks is a connection to UDisks2 for one operation.
type udisks struct {
	c   *dbus.Client
	opt Options
}

func openUDisks(ctx context.Context, opt Options) (*udisks, error) {
	c, err := dbus.SystemClientContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return &udisks{c: c, opt: opt}, nil
}

func (u *udisks) Close() { u.c.Close() }

// options is the a{sv} of UDisks2 method options.
func (u *udisks) options(unmount bool) map[string]any {
	o := map[string]any{}
	if u.opt.NoAuthPrompt {
		o["auth.no_user_interaction"] = true
	}
	if unmount && u.opt.Force {
		o["force"] = true
	}
	return o
}

// call calls a UDisks2 method and turns its errors into the package's.
func (u *udisks) call(ctx context.Context, path, iface, member, sig string, args ...any) ([]any, error) {
	vs, err := u.c.Call(ctx, udName, path, iface, member, sig, args...)
	if err != nil {
		return nil, udError(err)
	}
	return vs, nil
}

// udError wraps a UDisks2 error with the sentinel it matches.
func udError(err error) error {
	var ce *dbus.CallError
	if !errors.As(err, &ce) {
		return err
	}
	name := strings.TrimPrefix(ce.Name, udName+".Error.")
	switch {
	case strings.HasPrefix(name, "NotAuthorized"), name == "Cancelled",
		ce.Name == "org.freedesktop.DBus.Error.AccessDenied":
		return fmt.Errorf("%w: %w", ErrNotAuthorized, err)
	case name == "DeviceBusy":
		return fmt.Errorf("%w: %w", ErrBusy, err)
	case ce.Name == dbus.ErrNameServiceUnknown, ce.Name == dbus.ErrNameNameHasNoOwner:
		// No UDisks2 on this system.
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	case name == "NotMounted", dbus.NoService(err):
		// The device has no such object or interface: no file system,
		// not encrypted.
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// resolve returns the object path of the block device at device. UDisks2
// knows the names udev gives a device; for another link to it, the file
// the link leads to is asked about.
func (u *udisks) resolve(ctx context.Context, device string) (string, error) {
	if device == "" {
		return "", ErrNotFound
	}
	obj, err := u.resolveName(ctx, device)
	if errors.Is(err, ErrNotFound) {
		if real, e := filepath.EvalSymlinks(device); e == nil && real != device {
			return u.resolveName(ctx, real)
		}
	}
	return obj, err
}

func (u *udisks) resolveName(ctx context.Context, device string) (string, error) {
	vs, err := u.c.Call(ctx, udName, udPath+"/Manager", udManager, "ResolveDevice", "a{sv}a{sv}",
		map[string]any{"path": device}, map[string]any{})
	if err != nil {
		if dbus.NoService(err) {
			// No UDisks2, or one older than 2.7.3 (2017).
			return "", fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		return "", udError(err)
	}
	if len(vs) == 1 {
		if ps, ok := vs[0].([]string); ok && len(ps) > 0 {
			return ps[0], nil
		}
	}
	return "", ErrNotFound
}

func (u *udisks) mountPoints(ctx context.Context, obj string) []string {
	v, err := u.c.GetProperty(ctx, udName, obj, udFS, "MountPoints")
	if err != nil {
		return nil
	}
	return byteStrings(v)
}

// byteStrings decodes an aay of NUL-terminated paths.
func byteStrings(v any) []string {
	var out []string
	switch vs := v.(type) {
	case []any:
		for _, e := range vs {
			if b, ok := e.([]byte); ok {
				out = append(out, trimNUL(b))
			}
		}
	case [][]byte:
		for _, b := range vs {
			out = append(out, trimNUL(b))
		}
	}
	return out
}

func opErr(op, device string, err error) error {
	return fmt.Errorf("volume: %s %s: %w", op, device, err)
}

func mount(ctx context.Context, device string, opt Options) (string, error) {
	u, err := openUDisks(ctx, opt)
	if err != nil {
		return "", opErr("mount", device, err)
	}
	defer u.Close()
	obj, err := u.resolve(ctx, device)
	if err != nil {
		return "", opErr("mount", device, err)
	}
	vs, err := u.call(ctx, obj, udFS, "Mount", "a{sv}", u.options(false))
	if err != nil {
		var ce *dbus.CallError
		if errors.As(err, &ce) && ce.Name == udName+".Error.AlreadyMounted" {
			if mps := u.mountPoints(ctx, obj); len(mps) > 0 {
				return mps[0], nil
			}
		}
		return "", opErr("mount", device, err)
	}
	if len(vs) == 1 {
		if s, ok := vs[0].(string); ok {
			return s, nil
		}
	}
	return "", opErr("mount", device, errors.New("bad reply from UDisks2"))
}

func unmount(ctx context.Context, device string, opt Options) error {
	u, err := openUDisks(ctx, opt)
	if err != nil {
		return opErr("unmount", device, err)
	}
	defer u.Close()
	obj, err := u.resolve(ctx, device)
	if err != nil {
		return opErr("unmount", device, err)
	}
	if _, err := u.call(ctx, obj, udFS, "Unmount", "a{sv}", u.options(true)); err != nil {
		return opErr("unmount", device, err)
	}
	return nil
}

// object is one object of GetManagedObjects: interface → property → value.
type object map[string]map[string]any

func (o object) str(iface, prop string) string {
	s, _ := o[iface][prop].(string)
	return s
}

func (o object) flag(iface, prop string) bool {
	b, _ := o[iface][prop].(bool)
	return b
}

func (u *udisks) objects(ctx context.Context) (map[string]object, error) {
	vs, err := u.call(ctx, udPath, "org.freedesktop.DBus.ObjectManager", "GetManagedObjects", "")
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("bad reply from UDisks2")
	}
	all, _ := vs[0].(map[string]any)
	out := make(map[string]object, len(all))
	for path, v := range all {
		ifaces, _ := v.(map[string]any)
		o := object{}
		for name, pv := range ifaces {
			props, _ := pv.(map[string]any)
			o[name] = props
		}
		out[path] = o
	}
	return out, nil
}

func eject(ctx context.Context, device string, opt Options) error {
	u, err := openUDisks(ctx, opt)
	if err != nil {
		return opErr("eject", device, err)
	}
	defer u.Close()
	obj, err := u.resolve(ctx, device)
	if err != nil {
		return opErr("eject", device, err)
	}
	objs, err := u.objects(ctx)
	if err != nil {
		return opErr("eject", device, err)
	}
	// The drive: of the block itself, or of the encrypted partition a
	// cleartext device is unlocked from.
	b := objs[obj]
	drive := b.str(udBlock, "Drive")
	if drive == "/" || drive == "" {
		if back := b.str(udBlock, "CryptoBackingDevice"); back != "/" && back != "" {
			drive = objs[back].str(udBlock, "Drive")
		}
	}
	if drive == "/" || drive == "" || objs[drive] == nil {
		return opErr("eject", device, fmt.Errorf("%w: not on a drive", ErrUnsupported))
	}
	// The drive's blocks, and the cleartext devices unlocked from them.
	onDrive := map[string]bool{}
	for p, o := range objs {
		if o.str(udBlock, "Drive") == drive {
			onDrive[p] = true
		}
	}
	var clear, parts []string
	for p, o := range objs {
		if onDrive[o.str(udBlock, "CryptoBackingDevice")] {
			clear = append(clear, p)
		}
	}
	for p := range onDrive {
		parts = append(parts, p)
	}
	sort.Strings(clear)
	sort.Strings(parts)
	for _, p := range append(clear, parts...) {
		fs, ok := objs[p][udFS]
		if !ok || len(byteStrings(fs["MountPoints"])) == 0 {
			continue
		}
		if _, err := u.call(ctx, p, udFS, "Unmount", "a{sv}", u.options(true)); err != nil {
			return opErr("eject", device, err)
		}
	}
	for _, p := range parts {
		if c := objs[p].str(udEncrypted, "CleartextDevice"); c != "" && c != "/" {
			if _, err := u.call(ctx, p, udEncrypted, "Lock", "a{sv}", u.options(false)); err != nil {
				return opErr("eject", device, err)
			}
		}
	}
	d := objs[drive]
	if d.flag(udDrive, "Ejectable") && d.flag(udDrive, "MediaAvailable") {
		if _, err := u.call(ctx, drive, udDrive, "Eject", "a{sv}", u.options(false)); err != nil {
			return opErr("eject", device, err)
		}
	}
	if d.flag(udDrive, "CanPowerOff") {
		// The file systems are unmounted, so the drive is safe to
		// unplug even if the system will not power it off.
		u.call(ctx, drive, udDrive, "PowerOff", "a{sv}", u.options(false))
	}
	return nil
}
