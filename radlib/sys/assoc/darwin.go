//go:build darwin

package assoc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

func loadLS() error {
	if err := objc.Framework("CoreServices"); err != nil {
		return ErrUnsupported
	}
	return nil
}

func bundleID(app App) (string, error) {
	id := app.ID
	main := objc.Class("NSBundle").Send("mainBundle").Send("bundleIdentifier").GoString()
	if main == "" {
		return "", ErrNotBundled
	}
	if id == "" {
		id = main
	}
	return id, nil
}

// utiFor returns the UTI for a file type: its UTI field, or the one
// macOS maps its MIME type to.
func utiFor(f FileType) objc.ID {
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

// RegisterContext makes the app bundle the default handler of the types
// through Launch Services. The bundle's Info.plist must declare them
// (CFBundleURLTypes, CFBundleDocumentTypes; app/pack writes these), or
// macOS ignores the request. The Launch Services calls do not block, so
// ctx is only checked before they start.
func RegisterContext(ctx context.Context, app App, t Types) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := loadLS(); err != nil {
		return err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	id, err := bundleID(app)
	if err != nil {
		return err
	}
	bid := objc.String(id)
	for _, s := range t.Schemes {
		st, err := objc.CallFunc("LSSetDefaultHandlerForURLScheme", objc.String(s), bid)
		if err != nil || int32(st) != 0 {
			return fmt.Errorf("assoc: LSSetDefaultHandlerForURLScheme %s: status %d", s, int32(st))
		}
	}
	for _, f := range t.Files {
		uti := utiFor(f)
		if uti == 0 {
			return fmt.Errorf("assoc: no UTI for %s", f.MIME)
		}
		st, err := objc.CallFunc("LSSetDefaultRoleHandlerForContentType", uti, uintptr(0xFFFFFFFF), bid) // kLSRolesAll
		if err != nil || int32(st) != 0 {
			return fmt.Errorf("assoc: LSSetDefaultRoleHandlerForContentType %s: status %d", f.MIME, int32(st))
		}
	}
	return nil
}

// UnregisterContext does nothing on macOS: Launch Services forgets an
// app's claims when the bundle is deleted.
func UnregisterContext(context.Context, App) error { return nil }

// Default returns the bundle identifier of the default handler for a
// MIME type or "x-scheme-handler/<scheme>", or "" with a nil error if
// there is none.
func Default(mime string) (string, error) {
	if err := loadLS(); err != nil {
		return "", err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	var r uintptr
	if scheme, ok := strings.CutPrefix(mime, "x-scheme-handler/"); ok {
		r, _ = objc.CallFunc("LSCopyDefaultHandlerForURLScheme", objc.String(scheme))
	} else {
		uti := utiFor(FileType{MIME: mime})
		if uti == 0 {
			return "", nil
		}
		r, _ = objc.CallFunc("LSCopyDefaultRoleHandlerForContentType", uti, uintptr(0xFFFFFFFF))
	}
	if r == 0 {
		return "", nil
	}
	s := objc.ID(r).GoString()
	objc.ID(r).Release()
	return s, nil
}

// IsDefault reports whether app is the default handler of every type.
func IsDefault(app App, t Types) (bool, error) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	if err := loadLS(); err != nil {
		return false, err
	}
	id, err := bundleID(app)
	if err != nil {
		return false, err
	}
	check := func(mime string) (bool, error) {
		got, err := Default(mime)
		return strings.EqualFold(got, id), err
	}
	for _, s := range t.Schemes {
		if ok, err := check("x-scheme-handler/" + s); !ok || err != nil {
			return false, err
		}
	}
	for _, f := range t.Files {
		if ok, err := check(f.MIME); !ok || err != nil {
			return false, err
		}
	}
	return true, nil
}

// Open opens a URL or file with its default handler, using open(1).
func Open(ctx context.Context, target string) error {
	// open(1) would take a file named "-a..." for its -a option, which
	// names an application to launch.
	out, err := exec.CommandContext(ctx, "open", optionSafe(target)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("assoc: open: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Receiver collects the URLs and files macOS asks the program to open,
// which arrive as Apple events rather than arguments. Create it early
// (before the application finishes launching, to catch the URL or file
// that launched it) on the main thread, and call Poll from the event
// loop after each event.
type Receiver struct{ sink *objc.Collector }

// NewReceiver installs handlers for the get-URL and open-documents
// Apple events. It replaces AppKit's own handlers for them.
func NewReceiver() (*Receiver, error) {
	if err := objc.Framework("AppKit"); err != nil {
		return nil, ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	mgr := objc.Class("NSAppleEventManager").Send("sharedAppleEventManager")
	if mgr == 0 {
		return nil, errors.New("assoc: no Apple event manager")
	}
	r := &Receiver{sink: objc.NewCollector()}
	// The handler method gets (event, replyEvent); addObject: takes the
	// first and ignores the second.
	for _, ev := range [][2]uint32{{fourCC("GURL"), fourCC("GURL")}, {fourCC("aevt"), fourCC("odoc")}} {
		mgr.Send("setEventHandler:andSelector:forEventClass:andEventID:", r.sink.ID(), r.sink.Sel(), ev[0], ev[1])
	}
	return r, nil
}

func fourCC(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// Poll returns the URLs and file paths received since the last call.
func (r *Receiver) Poll() (urls, files []string) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	for _, ev := range r.sink.Drain() {
		direct := ev.Send("paramDescriptorForKeyword:", uintptr(fourCC("----")))
		if uint32(ev.SendUint("eventClass")) == fourCC("GURL") {
			if s := direct.Send("stringValue").GoString(); s != "" {
				urls = append(urls, s)
			}
		} else {
			n := int(direct.SendUint("numberOfItems"))
			for i := 1; i <= n; i++ {
				item := direct.Send("descriptorAtIndex:", i)
				if u := item.Send("fileURLValue"); u != 0 {
					files = append(files, u.Send("path").GoString())
				}
			}
		}
		ev.Release()
	}
	return urls, files
}

// Close removes the handlers.
func (r *Receiver) Close() error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	mgr := objc.Class("NSAppleEventManager").Send("sharedAppleEventManager")
	mgr.Send("removeEventHandlerForEventClass:andEventID:", fourCC("GURL"), fourCC("GURL"))
	mgr.Send("removeEventHandlerForEventClass:andEventID:", fourCC("aevt"), fourCC("odoc"))
	r.sink.Free()
	return nil
}
