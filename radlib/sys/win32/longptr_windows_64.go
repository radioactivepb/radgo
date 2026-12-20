//go:build windows && (amd64 || arm64)

package win32

const (
	getWindowLongPtrName = "GetWindowLongPtrW"
	setWindowLongPtrName = "SetWindowLongPtrW"
)
