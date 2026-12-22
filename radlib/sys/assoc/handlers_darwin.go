//go:build darwin

package assoc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/lsreg"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

const lsRolesAll = 0xFFFFFFFF // kLSRolesAll

// Handlers returns the applications that can open the MIME type
// ("image/png") or URL scheme ("x-scheme-handler/https"), the default
// first and the rest by name, as Launch Services lists them
// (LSCopyAllRoleHandlersForContentType, LSCopyAllHandlersForURLScheme).
// Applications Launch Services knows of but cannot find on disk are left
// out. The list is empty when nothing handles the type.
func Handlers(mime string) ([]Handler, error) {
	if err := checkMIME(mime); err != nil {
		return nil, err
	}
	if err := loadLS(); err != nil {
		return nil, err
	}
	if err := objc.Framework("AppKit"); err != nil {
		return nil, ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	var r uintptr
	if scheme, ok := strings.CutPrefix(strings.ToLower(mime), "x-scheme-handler/"); ok {
		r, _ = objc.CallFunc("LSCopyAllHandlersForURLScheme", objc.String(scheme))
	} else {
		uti := lsreg.UTI(lsreg.File{MIME: mime})
		if uti == 0 {
			return nil, nil
		}
		r, _ = objc.CallFunc("LSCopyAllRoleHandlersForContentType", uti, uintptr(lsRolesAll))
	}
	var ids []string
	if r != 0 {
		for _, id := range objc.ID(r).Items() {
			ids = append(ids, id.GoString())
		}
		objc.ID(r).Release()
	}
	def, _ := Default(mime)
	return macHandlers(ids, def), nil
}

// HandlersForFile returns the applications that can open the file at
// path, the default first, as Launch Services lists them for the file
// itself (LSCopyApplicationURLsForURL), which knows types that have no
// MIME name.
func HandlersForFile(path string) ([]Handler, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("assoc: %w", err)
	}
	if err := loadLS(); err != nil {
		return nil, err
	}
	if err := objc.Framework("AppKit"); err != nil {
		return nil, ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	u := objc.FileURL(abs)
	var ids []string
	if r, _ := objc.CallFunc("LSCopyApplicationURLsForURL", u, uintptr(lsRolesAll)); r != 0 {
		for _, app := range objc.ID(r).Items() {
			if id := objc.Class("NSBundle").Send("bundleWithURL:", app).Send("bundleIdentifier").GoString(); id != "" {
				ids = append(ids, id)
			}
		}
		objc.ID(r).Release()
	}
	def := ""
	if r, _ := objc.CallFunc("LSCopyDefaultApplicationURLForURL", u, uintptr(lsRolesAll), uintptr(0)); r != 0 {
		def = objc.Class("NSBundle").Send("bundleWithURL:", objc.ID(r)).Send("bundleIdentifier").GoString()
		objc.ID(r).Release()
	}
	return macHandlers(ids, def), nil
}

// macHandlers turns bundle identifiers into Handlers, inside an
// autorelease pool.
func macHandlers(ids []string, def string) []Handler {
	ws := objc.Class("NSWorkspace").Send("sharedWorkspace")
	fm := objc.Class("NSFileManager").Send("defaultManager")
	var out []Handler
	seen := map[string]bool{}
	for _, id := range ids {
		key := strings.ToLower(id)
		if id == "" || seen[key] || len(out) >= maxHandlers {
			continue
		}
		seen[key] = true
		u := ws.Send("URLForApplicationWithBundleIdentifier:", objc.String(id))
		if u == 0 {
			continue
		}
		path := u.Send("path").GoString()
		name := strings.TrimSuffix(fm.Send("displayNameAtPath:", objc.String(path)).GoString(), ".app")
		out = append(out, Handler{ID: id, Name: name, Icon: path, Default: strings.EqualFold(id, def)})
	}
	slices.SortStableFunc(out, func(a, b Handler) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// OpenWith opens the files or URLs with the handler, as choosing it in
// an "Open with" menu does. Relative paths are made absolute. It returns
// once the program has been asked to open them; ctx bounds that.
//
// On macOS h.ID is the bundle identifier (any installed application, not
// only one from Handlers), and the targets go to it through open(1) -b.
func OpenWith(ctx context.Context, h Handler, targets ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if len(targets) == 0 {
		return errors.New("assoc: open with: no targets")
	}
	if h.ID == "" || strings.HasPrefix(h.ID, "-") || hasControl(h.ID) {
		return fmt.Errorf("assoc: open with: invalid bundle identifier %q", h.ID)
	}
	args := []string{"-b", h.ID}
	for _, t := range targets {
		if t == "" || hasControl(t) {
			return fmt.Errorf("assoc: open with: invalid target %q", t)
		}
		if u, err := url.Parse(t); err == nil && len(u.Scheme) > 1 && !filepath.IsAbs(t) {
			args = append(args, t)
			continue
		}
		abs, err := filepath.Abs(t)
		if err != nil {
			return fmt.Errorf("assoc: open with: %w", err)
		}
		args = append(args, abs)
	}
	out, err := exec.CommandContext(ctx, "open", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("assoc: open with %s: %v: %s", h.ID, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Reveal shows the files or folders selected in the file manager, as a
// "Show in folder" command does. Each path must exist; relative paths
// are made absolute.
//
// On macOS it selects them in Finder windows through NSWorkspace's
// activateFileViewerSelectingURLs:, which does not block; ctx is only
// checked before the call.
func Reveal(ctx context.Context, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	abs, err := revealPaths(paths)
	if err != nil {
		return err
	}
	if err := objc.Framework("AppKit"); err != nil {
		return ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	arr := objc.Class("NSMutableArray").Send("array")
	for _, p := range abs {
		arr.Send("addObject:", objc.FileURL(p))
	}
	objc.Class("NSWorkspace").Send("sharedWorkspace").Send("activateFileViewerSelectingURLs:", arr)
	return nil
}
