//go:build windows

package win32

// COINIT_* values for CoInitializeEx's dwCoInit argument.
const (
	COINIT_MULTITHREADED     = 0x0 // free-threaded apartment (MTA)
	COINIT_APARTMENTTHREADED = 0x2 // single-threaded apartment (STA)
	COINIT_DISABLE_OLE1DDE   = 0x4 // do not use the old DDE-based OLE1
	COINIT_SPEED_OVER_MEMORY = 0x8 // trade memory for speed
)

var (
	procCoInitializeEx = ole32.Proc("CoInitializeEx")
	procCoUninitialize = ole32.Proc("CoUninitialize")
)

// CoInitializeEx initializes COM on the calling thread with the given
// COINIT_ flags. It returns nil when the thread is initialized (S_OK) or
// already was in the same mode (S_FALSE, reported as nil too); both
// must be balanced by one CoUninitialize on the same thread. A failure
// returns the HRESULT as an error, notably 0x80010106 (RPC_E_CHANGED_MODE)
// when the thread is already initialized in the other apartment mode; in
// that case COM is usable and CoUninitialize must not be called.
//
// COM state belongs to an OS thread, so call it, and CoUninitialize,
// from a goroutine locked with runtime.LockOSThread.
func CoInitializeEx(coInit uint32) error {
	if err := procCoInitializeEx.Find(); err != nil {
		return err
	}
	r, _, _ := procCoInitializeEx.Call(0, uintptr(coInit))
	if h := HRESULT(int32(r)); h.Failed() {
		return h
	}
	return nil
}

// CoUninitialize balances one successful CoInitializeEx on the calling
// thread. It does nothing if ole32.dll cannot be loaded.
func CoUninitialize() {
	if procCoUninitialize.Find() == nil {
		procCoUninitialize.Call()
	}
}
