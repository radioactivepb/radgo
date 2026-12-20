//go:build windows

package notify

import (
	"context"
	"errors"
	"image"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// open picks the backend: WinRT when asked for, or when Backend is empty
// and DesktopEntry is set and WinRT toasts work; else the balloon.
func open(ctx context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	switch o.Backend {
	case WinRT:
		if o.DesktopEntry == "" {
			return nil, "", errors.New("notify: the WinRT backend needs Options.DesktopEntry")
		}
		b, err := openWinRT(ctx, o, emit)
		if err != nil {
			return nil, "", err
		}
		return b, WinRT, nil
	case "":
		if o.DesktopEntry != "" {
			b, err := openWinRT(ctx, o, emit)
			if err == nil {
				return b, WinRT, nil
			}
			if ctx.Err() != nil {
				return nil, "", err
			}
		}
	case Balloon:
	default:
		return nil, "", ErrUnavailable
	}
	return openBalloon(ctx, o, emit)
}

// openBalloon starts the balloon backend.
func openBalloon(ctx context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	api := &winBalloonAPI{shared: map[win32.HICON]bool{}}
	name := o.AppName
	if name == "" {
		name = o.DesktopEntry
	}
	b := &balloon{api: api, emit: emit, appName: name}
	w, err := winshell.Start(balloonCallback, b.handle)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	actx, cancel := attempt(ctx, o)
	defer cancel()
	err = w.Call(actx, func() error {
		b.hwnd = w.HWND()
		b.taskbarMsg = winshell.TaskbarCreated()
		return nil
	})
	if err != nil {
		w.Close(b.closeOn)
		return nil, "", err
	}
	return &winBalloon{w: w, b: b}, Balloon, nil
}

// winBalloon runs the balloon backend on its window's thread.
type winBalloon struct {
	w *winshell.Window
	b *balloon
}

func (wb *winBalloon) send(ctx context.Context, id string, n *Notification) error {
	c := *n
	return wb.call(ctx, func() error { return wb.b.sendOn(id, &c) })
}

func (wb *winBalloon) withdraw(ctx context.Context, id string) error {
	return wb.call(ctx, func() error { return wb.b.withdrawOn(id) })
}

func (wb *winBalloon) call(ctx context.Context, f func() error) error {
	err := wb.w.Call(ctx, f)
	if err == winshell.ErrClosed {
		return ErrClosed
	}
	return err
}

func (*winBalloon) capabilities(context.Context) ([]string, error) {
	return append([]string(nil), balloonCaps...), nil
}

func (wb *winBalloon) close() error {
	wb.w.Close(wb.b.closeOn)
	return nil
}

// winBalloonAPI is balloonAPI on Windows.
type winBalloonAPI struct {
	shared map[win32.HICON]bool // icons that must not be destroyed
}

func (*winBalloonAPI) notifyIcon(msg uint32, nid *win32.NotifyIconData) error {
	return win32.Shell_NotifyIcon(msg, nid)
}

func (a *winBalloonAPI) appIcon() win32.HICON {
	h, shared := winshell.ResourceIcon("", winshell.SmallIconSize())
	if shared {
		a.shared[h] = true
	}
	return h
}

func (*winBalloonAPI) picture(img image.Image, icon string) win32.HICON {
	size := winshell.LargeIconSize()
	if img != nil {
		if h, err := winshell.CreateIcon(img, size); err == nil {
			return h
		}
	}
	// Only local paths: a UNC path would make Windows send the user's
	// credentials to its host.
	if localPath(icon, ".ico") {
		if h, err := winshell.FileIcon(icon, size); err == nil {
			return h
		}
	}
	return 0
}

func (a *winBalloonAPI) destroyIcon(h win32.HICON) {
	if !a.shared[h] {
		_ = win32.DestroyIcon(h)
	}
}
