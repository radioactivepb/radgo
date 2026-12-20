//go:build windows

package window

import "syscall"

// CoInitializeEx and CoUninitialize are not exported by radlib's
// sys/win32 (its BrowseForFolder calls them itself); they are declared
// here until radlib exports them. ole32.dll is a KnownDLL, so the lazy
// load by name can't pick up a planted copy.
var (
	ole32              = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
)

// comInit makes the calling thread (the UI thread) a single-threaded
// COM apartment for as long as the backend lives, and reports whether
// comUninit must balance it (S_OK or S_FALSE; not RPC_E_CHANGED_MODE).
//
// Why (#86): the common file dialogs are COM-based. On a thread without
// COM, GetOpenFileName and SHBrowseForFolder start an apartment for
// each dialog and tear it down before they return, and that teardown
// (unloading the shell's namespace extensions and their threads) took
// seconds after the dialog had closed, with the app blocked in
// ShowFileDialog all along. With the apartment held here, their own
// CoInitializeEx and CoUninitialize only nest.
func comInit() bool {
	if procCoInitializeEx.Find() != nil {
		return false
	}
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
	return int32(hr) >= 0
}

// comUninit balances a comInit that returned true, on the same thread.
func comUninit() {
	if procCoUninitialize.Find() == nil {
		procCoUninitialize.Call()
	}
}
