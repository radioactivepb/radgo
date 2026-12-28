package privilege

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var procSetTokenInformation = advapi32.Proc("SetTokenInformation")

// OwnAsAdministrators makes administrators the owner of all that this
// process creates from now on. It is the default with administrator rights,
// but a policy can make it the person, who could then change the files
// without them.
func OwnAsAdministrators() error {
	const tokenOwner, tokenAdjustDefault = 4, 0x0080
	sid, err := syscall.StringToSid("S-1-5-32-544")
	if err != nil {
		return err
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	var t syscall.Token
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_QUERY|tokenAdjustDefault, &t); err != nil {
		return err
	}
	defer t.Close()
	r, _, err := procSetTokenInformation.Call(uintptr(t), tokenOwner, uintptr(unsafe.Pointer(&sid)), unsafe.Sizeof(sid))
	runtime.KeepAlive(sid)
	if r == 0 {
		return fmt.Errorf("SetTokenInformation: %w", err)
	}
	return nil
}
