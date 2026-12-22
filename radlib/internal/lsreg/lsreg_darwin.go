//go:build darwin

package lsreg

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

const rolesAll = uintptr(0xFFFFFFFF) // kLSRolesAll

// File is a file type: its MIME name and, when known, its UTI.
type File struct{ MIME, UTI string }

// Load opens the framework that holds Launch Services.
func Load() error { return objc.Framework("CoreServices") }

// UTI returns f's Uniform Type Identifier: its UTI field, or the one
// macOS maps the MIME type to, 0 if there is none. The string is
// autoreleased: call it, after Load, inside a pool.
func UTI(f File) objc.ID {
	if f.UTI != "" {
		return objc.String(f.UTI)
	}
	tag := objc.String("public.mime-type") // kUTTagClassMIMEType
	r, _ := objc.CallFunc("UTTypeCreatePreferredIdentifierForTag", tag, objc.String(f.MIME), objc.ID(0))
	if r == 0 {
		return 0
	}
	return objc.ID(r).Send("autorelease")
}

// RegisterBundle tells Launch Services about the .app at path, reading
// its Info.plist again, as the Finder does for an app it copies.
func RegisterBundle(path string) error {
	if err := Load(); err != nil {
		return err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	url := objc.Class("NSURL").Send("fileURLWithPath:isDirectory:", objc.String(path), true)
	st, err := objc.CallFunc("LSRegisterURL", url, true)
	return status("LSRegisterURL", path, st, err)
}

// SetDefaults makes the app with the bundle identifier id the default
// handler of the URL schemes and file types. Launch Services must know
// the app, and its Info.plist must declare them.
func SetDefaults(id string, schemes []string, files []File) error {
	if err := Load(); err != nil {
		return err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	bid := objc.String(id)
	for _, s := range schemes {
		st, err := objc.CallFunc("LSSetDefaultHandlerForURLScheme", objc.String(s), bid)
		if err := status("LSSetDefaultHandlerForURLScheme", s, st, err); err != nil {
			return err
		}
	}
	for _, f := range files {
		uti := UTI(f)
		if uti == 0 {
			return fmt.Errorf("no UTI for %s", f.MIME)
		}
		st, err := objc.CallFunc("LSSetDefaultRoleHandlerForContentType", uti, rolesAll, bid)
		if err := status("LSSetDefaultRoleHandlerForContentType", f.MIME, st, err); err != nil {
			return err
		}
	}
	return nil
}

func status(fn, what string, st uintptr, err error) error {
	if err != nil {
		return fmt.Errorf("%s %s: %w", fn, what, err)
	}
	if int32(st) != 0 {
		return fmt.Errorf("%s %s: status %d", fn, what, int32(st))
	}
	return nil
}
