//go:build windows && (386 || arm)

package win32

// 32-bit user32 has no ...LongPtr exports; they are macros for these.
const (
	getWindowLongPtrName = "GetWindowLongW"
	setWindowLongPtrName = "SetWindowLongW"
)
