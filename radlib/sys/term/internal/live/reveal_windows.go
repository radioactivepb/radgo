package live

import (
	"io"
	"os"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                       = win32.NewDLL("kernel32.dll")
	procGetConsoleScreenBufferInfo = kernel32.Proc("GetConsoleScreenBufferInfo")
	procSetConsoleCursorPosition   = kernel32.Proc("SetConsoleCursorPosition")
)

type coord struct{ X, Y int16 }

type smallRect struct{ Left, Top, Right, Bottom int16 }

// consoleScreenBufferInfo is CONSOLE_SCREEN_BUFFER_INFO.
type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

// reveal brings the console's window to the cursor when the cursor is
// outside it.
//
// The classic console (conhost without a pseudoconsole) keeps a buffer
// taller than its window. When the window is made a row or two high, it
// can come to rest below the cursor's row. Escape sequences count rows
// from the top of the window, so a draw would then start on a row that
// is not the cursor's, and the rows drawn before stay as a copy. Setting
// the cursor to the position it has makes the console scroll the window
// to it. Windows Terminal and other pseudoconsole hosts keep the window
// and the buffer the same, so there this does nothing.
func reveal(w io.Writer) {
	f, ok := w.(*os.File)
	if !ok {
		return
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return
	}
	rc.Control(func(fd uintptr) {
		var info consoleScreenBufferInfo
		if r, _, _ := procGetConsoleScreenBufferInfo.Call(fd, uintptr(unsafe.Pointer(&info))); r == 0 {
			return // not a console, or the function is missing
		}
		if y := info.CursorPosition.Y; y >= info.Window.Top && y <= info.Window.Bottom {
			return
		}
		// COORD is passed by value: X in the low word, Y in the high.
		pos := uintptr(uint16(info.CursorPosition.X)) | uintptr(uint16(info.CursorPosition.Y))<<16
		procSetConsoleCursorPosition.Call(fd, pos)
	})
}
