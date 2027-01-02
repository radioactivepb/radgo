//go:build windows

package d3d11

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	dcompLib            = win32.NewDLL("dcomp.dll")
	createComposition   = dcompLib.Proc("DCompositionCreateDevice")
	createSurfaceHandle = dcompLib.Proc("DCompositionCreateSurfaceHandle")

	idComposition = syscall.GUID{Data1: 0xc37ea93a, Data2: 0xe7aa, Data3: 0x450d, Data4: [8]byte{0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}} // IDCompositionDevice
)

const (
	// IDCompositionDevice
	compCommit            = 3
	compWait              = 4 // WaitForCommitCompletion
	compCreateTarget      = 6 // CreateTargetForHwnd
	compCreateVisual      = 7
	compSurfaceFromHandle = 10
	// IDCompositionTarget
	targetSetRoot = 3
	// IDCompositionVisual
	visualSetContent = 15

	surfaceAccess = 3 // COMPOSITIONOBJECT_ALL_ACCESS
	belowChildren = 0
)

// layerWait is how long the window's thread waits for Windows at most.
const layerWait = 100 * time.Millisecond

// Layer is a picture over what a window shows, of DirectComposition. The
// window goes on to have what GDI and a [Chain] have drawn on it, and shows
// that again once the layer is gone. Windows lets only the window's own
// process make one. What draws the picture may be in another, with the handle
// Surface: see [Device.NewWideChain].
type Layer struct {
	Surface win32.Handle

	comp, target, visual object
	shown                bool
}

// NewLayer makes a layer for a window, which doesn't show it yet. No graphics
// driver has a part in it.
func NewLayer(hwnd win32.HWND) (*Layer, error) {
	l := &Layer{}
	if err := l.open(hwnd); err != nil {
		l.Close()
		return nil, fmt.Errorf("d3d11: %w", err)
	}
	return l, nil
}

func (l *Layer) open(hwnd win32.HWND) error {
	if err := createComposition.Find(); err != nil {
		return err
	}
	if err := createSurfaceHandle.Find(); err != nil {
		return err
	}
	r, _, _ := createComposition.Call(0, uintptr(unsafe.Pointer(&idComposition)), uintptr(unsafe.Pointer(&l.comp)))
	if err := check("DCompositionCreateDevice", r); err != nil {
		return err
	}
	r, _, _ = createSurfaceHandle.Call(surfaceAccess, 0, uintptr(unsafe.Pointer(&l.Surface)))
	if err := check("DCompositionCreateSurfaceHandle", r); err != nil {
		return err
	}
	if err := l.comp.try("CreateTargetForHwnd", compCreateTarget, uintptr(hwnd), belowChildren, uintptr(unsafe.Pointer(&l.target))); err != nil {
		return err
	}
	if err := l.comp.try("CreateVisual", compCreateVisual, uintptr(unsafe.Pointer(&l.visual))); err != nil {
		return err
	}
	var content object
	if err := l.comp.try("CreateSurfaceFromHandle", compSurfaceFromHandle, uintptr(l.Surface), uintptr(unsafe.Pointer(&content))); err != nil {
		return err
	}
	defer content.release()
	return l.visual.try("SetContent", visualSetContent, uintptr(content))
}

// Show has the window show the layer from its next refresh on.
func (l *Layer) Show() error {
	if l.shown {
		return nil
	}
	l.shown = true
	return l.set(l.visual)
}

// Hide takes the layer away. It waits until the window is without it, so that
// what draws the layer can end, but not for long.
func (l *Layer) Hide() {
	if !l.shown {
		return
	}
	l.shown = false
	if l.set(0) != nil {
		return
	}
	done, comp := make(chan struct{}), l.comp
	comp.call(1) // AddRef, since Close may come before the end
	go func() {
		comp.call(compWait)
		comp.release()
		close(done)
	}()
	t := time.NewTimer(layerWait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C: // the screen is off, for example
	}
}

func (l *Layer) set(visual object) error {
	if err := l.target.try("SetRoot", targetSetRoot, uintptr(visual)); err != nil {
		return fmt.Errorf("d3d11: %w", err)
	}
	if err := l.comp.try("Commit", compCommit); err != nil {
		return fmt.Errorf("d3d11: %w", err)
	}
	return nil
}

// Close ends the layer.
func (l *Layer) Close() {
	l.Hide()
	for _, x := range []object{l.visual, l.target, l.comp} {
		x.release()
	}
	if l.Surface != 0 {
		win32.CloseHandle(l.Surface)
	}
	*l = Layer{}
}
