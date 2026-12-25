package a11y

import "syscall"

var zzPostMessage = syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW")

func zzPost(hwnd uintptr, msg uint32) { zzPostMessage.Call(hwnd, uintptr(msg), 0, 0) }
