package service

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	advapi32 = win32.NewDLL("advapi32.dll")

	procOpenSCManagerW       = advapi32.Proc("OpenSCManagerW")
	procCreateServiceW       = advapi32.Proc("CreateServiceW")
	procOpenServiceW         = advapi32.Proc("OpenServiceW")
	procChangeServiceConfigW = advapi32.Proc("ChangeServiceConfigW")
	procChangeServiceConfig2 = advapi32.Proc("ChangeServiceConfig2W")
	procStartServiceW        = advapi32.Proc("StartServiceW")
	procControlService       = advapi32.Proc("ControlService")
	procQueryServiceStatusEx = advapi32.Proc("QueryServiceStatusEx")
	procQueryServiceConfigW  = advapi32.Proc("QueryServiceConfigW")
	procDeleteService        = advapi32.Proc("DeleteService")
	procCloseServiceHandle   = advapi32.Proc("CloseServiceHandle")

	procRegCreateKeyExW = advapi32.Proc("RegCreateKeyExW")
	procRegSetValueExW  = advapi32.Proc("RegSetValueExW")
	procRegGetValueW    = advapi32.Proc("RegGetValueW")
	procRegDeleteValueW = advapi32.Proc("RegDeleteValueW")
	procRegCloseKey     = advapi32.Proc("RegCloseKey")
	procRegOpenKeyExW   = advapi32.Proc("RegOpenKeyExW")
	procRegDeleteKeyExW = advapi32.Proc("RegDeleteKeyExW")
)

const (
	servicesKey = `SYSTEM\CurrentControlSet\Services\`
	eventLogKey = `SYSTEM\CurrentControlSet\Services\EventLog\Application\`
	// eventMessageFile holds messages 1 to 1000 as "%1", so an entry
	// shows its own text.
	eventMessageFile = `%SystemRoot%\System32\EventCreate.exe`

	// failureResetSeconds is when the SCM forgets earlier failures.
	failureResetSeconds = 24 * 60 * 60
)

// scmErr maps access denied to ErrNeedsElevation.
func scmErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.Errno(errAccessDenied)) {
		return fmt.Errorf("%w (%s: %v)", ErrNeedsElevation, op, err)
	}
	return fmt.Errorf("service: %s: %w", op, err)
}

func utf16p(s string) (*uint16, error) { return syscall.UTF16PtrFromString(s) }

type scHandle uintptr

func (h scHandle) close() { procCloseServiceHandle.Call(uintptr(h)) }

func openSCM(access uint32) (scHandle, error) {
	r, _, err := procOpenSCManagerW.Call(0, 0, uintptr(access))
	if r == 0 {
		return 0, scmErr("OpenSCManager", err)
	}
	return scHandle(r), nil
}

// openService returns ErrNotInstalled for a missing service.
func openService(m scHandle, name string, access uint32) (scHandle, error) {
	np, err := utf16p(name)
	if err != nil {
		return 0, err
	}
	r, _, err := procOpenServiceW.Call(uintptr(m), uintptr(unsafe.Pointer(np)), uintptr(access))
	if r == 0 {
		if errors.Is(err, syscall.Errno(errServiceDoesNotExist)) {
			return 0, ErrNotInstalled
		}
		return 0, scmErr("OpenService", err)
	}
	return scHandle(r), nil
}

// ownService reports whether the service key carries this package's
// marker.
func ownService(name string) bool {
	_, err := regString(win32.HKEY_LOCAL_MACHINE, servicesKey+name, winMarkerValue)
	return err == nil
}

func install(ctx context.Context, c *Config) error {
	if c.Scope != System {
		return fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	if len(c.Listen) > 0 {
		return fmt.Errorf("%w (Config.Listen is systemd only)", ErrUnsupported)
	}
	account, _ := windowsAccount(c.Account, c.Name)
	if !c.AllowWritableExec {
		if err := checkWinExecSafe(c.Exec[0]); err != nil {
			return err
		}
	}
	words := append(append([]string(nil), c.Exec...), c.Args...)
	cmd, err := utf16p(winCommandLine(words))
	if err != nil {
		return err
	}
	name, err := utf16p(c.Name)
	if err != nil {
		return err
	}
	display := c.DisplayName
	if display == "" {
		display = c.Name
	}
	disp, err := utf16p(display)
	if err != nil {
		return err
	}
	acct, err := utf16p(account)
	if err != nil {
		return err
	}
	startType := uintptr(serviceAutoStart)
	if c.Start == StartManual {
		startType = serviceDemandStart
	}

	m, err := openSCM(scManagerConnect | scManagerCreateService)
	if err != nil {
		return err
	}
	defer m.close()
	s, err := openService(m, c.Name, serviceAllAccess)
	switch {
	case err == nil:
		if !ownService(c.Name) {
			s.close()
			return fmt.Errorf("%w: service %s", ErrExists, c.Name)
		}
		r, _, e := procChangeServiceConfigW.Call(uintptr(s), serviceWin32OwnProcess, startType, serviceErrorNormal,
			uintptr(unsafe.Pointer(cmd)), 0, 0, 0, uintptr(unsafe.Pointer(acct)), 0, uintptr(unsafe.Pointer(disp)))
		if r == 0 {
			s.close()
			return scmErr("ChangeServiceConfig", e)
		}
	case errors.Is(err, ErrNotInstalled):
		r, _, e := procCreateServiceW.Call(uintptr(m), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(disp)),
			serviceAllAccess, serviceWin32OwnProcess, startType, serviceErrorNormal,
			uintptr(unsafe.Pointer(cmd)), 0, 0, 0, uintptr(unsafe.Pointer(acct)), 0)
		if r == 0 {
			if errors.Is(e, syscall.Errno(errServiceExists)) || errors.Is(e, syscall.Errno(errServiceMarkedForDelete)) {
				return fmt.Errorf("%w: service %s (%v)", ErrExists, c.Name, e)
			}
			return scmErr("CreateService", e)
		}
		s = scHandle(r)
		if err := regSetString(win32.HKEY_LOCAL_MACHINE, servicesKey+c.Name, winMarkerValue, "1"); err != nil {
			procDeleteService.Call(uintptr(s))
			s.close()
			return scmErr("marking the service", err)
		}
	default:
		return err
	}
	defer s.close()

	if err := setDescription(s, c.Description); err != nil {
		return err
	}
	if err := setFailureActions(s, c); err != nil {
		return err
	}
	if env := winEnv(c); len(env) > 0 {
		if err := regSetMulti(win32.HKEY_LOCAL_MACHINE, servicesKey+c.Name, "Environment", env); err != nil {
			return scmErr("setting Environment", err)
		}
	} else if err := regDeleteValue(win32.HKEY_LOCAL_MACHINE, servicesKey+c.Name, "Environment"); err != nil && !isNotFound(err) {
		return scmErr("clearing Environment", err)
	}
	return registerEventSource(c.Name)
}

func setDescription(s scHandle, desc string) error {
	dp, err := utf16p(desc) // an empty string clears it
	if err != nil {
		return err
	}
	// Pointer fields, not uintptr: the SCM reads them during the call,
	// so the GC must see them.
	d := &serviceDescription{Description: dp}
	r, _, e := procChangeServiceConfig2.Call(uintptr(s), serviceConfigDescription, uintptr(unsafe.Pointer(d)))
	runtime.KeepAlive(d)
	if r == 0 {
		return scmErr("setting the description", e)
	}
	return nil
}

// setFailureActions makes the SCM restart the service after a failure,
// including a stop with a non-zero exit code, or not at all.
func setFailureActions(s scHandle, c *Config) error {
	actions := new([3]scAction)
	fa := &serviceFailureActions{SAActions: &actions[0]} // Actions 0: delete
	flag := serviceFailureActionsFlag{}
	if c.Restart != RestartNever {
		delay := uint32(c.RestartDelay / time.Millisecond)
		for i := range actions {
			actions[i] = scAction{Type: scActionRestart, Delay: delay}
		}
		fa.ResetPeriod = failureResetSeconds
		fa.Actions = uint32(len(actions))
		flag.FailureActionsOnNonCrashFailures = 1
	}
	r, _, e := procChangeServiceConfig2.Call(uintptr(s), serviceConfigFailureActions, uintptr(unsafe.Pointer(fa)))
	runtime.KeepAlive(fa)
	runtime.KeepAlive(actions)
	if r == 0 {
		return scmErr("setting failure actions", e)
	}
	r, _, e = procChangeServiceConfig2.Call(uintptr(s), serviceConfigFailureActionsFlag, uintptr(unsafe.Pointer(&flag)))
	if r == 0 {
		return scmErr("setting the failure actions flag", e)
	}
	return nil
}

// registerEventSource registers name as an Application event log source,
// unless another program registered it.
func registerEventSource(name string) error {
	key := eventLogKey + name
	exists, err := regKeyExists(win32.HKEY_LOCAL_MACHINE, key)
	if err != nil {
		return nil // a key this package cannot read is not its own: leave it
	}
	if exists {
		if _, err := regString(win32.HKEY_LOCAL_MACHINE, key, winMarkerValue); err != nil {
			return nil // someone else's source: log through it, change nothing
		}
	}
	if err := regSetValue(win32.HKEY_LOCAL_MACHINE, key, "EventMessageFile", regExpandSZ, utf16Bytes(eventMessageFile)); err != nil {
		return scmErr("registering the event source", err)
	}
	types := [4]byte{7} // error, warning, information
	if err := regSetValue(win32.HKEY_LOCAL_MACHINE, key, "TypesSupported", regDWORD, types[:]); err != nil {
		return scmErr("registering the event source", err)
	}
	if err := regSetString(win32.HKEY_LOCAL_MACHINE, key, winMarkerValue, "1"); err != nil {
		return scmErr("registering the event source", err)
	}
	return nil
}

func uninstall(ctx context.Context, scope Scope, name string) error {
	if scope != System {
		return fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	m, err := openSCM(scManagerConnect)
	if err != nil {
		return err
	}
	defer m.close()
	s, err := openService(m, name, accessDelete|serviceStop|serviceQueryStatus)
	if err != nil {
		return err
	}
	defer s.close()
	if !ownService(name) {
		return fmt.Errorf("%w: service %s", ErrExists, name)
	}
	if err := stopAndWait(ctx, s); err != nil {
		return err
	}
	r, _, e := procDeleteService.Call(uintptr(s))
	if r == 0 && !errors.Is(e, syscall.Errno(errServiceMarkedForDelete)) {
		return scmErr("DeleteService", e)
	}
	if _, err := regString(win32.HKEY_LOCAL_MACHINE, eventLogKey+name, winMarkerValue); err == nil {
		if err := regDeleteTree(win32.HKEY_LOCAL_MACHINE, eventLogKey+name); err != nil {
			return scmErr("removing the event source", err)
		}
	}
	return nil
}

func start(ctx context.Context, scope Scope, name string) error {
	if scope != System {
		return fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	m, err := openSCM(scManagerConnect)
	if err != nil {
		return err
	}
	defer m.close()
	s, err := openService(m, name, serviceStart|serviceQueryStatus)
	if err != nil {
		return err
	}
	defer s.close()
	r, _, e := procStartServiceW.Call(uintptr(s), 0, 0)
	if r == 0 && !errors.Is(e, syscall.Errno(errServiceAlreadyRunning)) {
		return scmErr("StartService", e)
	}
	for {
		st, err := queryStatus(s)
		if err != nil {
			return err
		}
		switch st.CurrentState {
		case serviceRunning:
			return nil
		case serviceStopped:
			if st.Win32ExitCode == 0 {
				return nil // it started, did its work and ended cleanly
			}
			return fmt.Errorf("service: %s stopped while starting (exit code %d)", name, exitCode(&st.serviceStatus))
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

func stop(ctx context.Context, scope Scope, name string) error {
	if scope != System {
		return fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	m, err := openSCM(scManagerConnect)
	if err != nil {
		return err
	}
	defer m.close()
	s, err := openService(m, name, serviceStop|serviceQueryStatus)
	if err != nil {
		return err
	}
	defer s.close()
	return stopAndWait(ctx, s)
}

func reload(ctx context.Context, scope Scope, name string) error {
	if scope != System {
		return fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	m, err := openSCM(scManagerConnect)
	if err != nil {
		return err
	}
	defer m.close()
	s, err := openService(m, name, servicePauseContinue|serviceQueryStatus) // a parameter change needs the first
	if err != nil {
		return err
	}
	defer s.close()
	for {
		var st serviceStatus
		r, _, e := procControlService.Call(uintptr(s), serviceControlParamChange, uintptr(unsafe.Pointer(&st)))
		if r != 0 {
			return nil
		}
		if !errors.Is(e, syscall.Errno(errServiceCannotAcceptCtrl)) {
			return reloadErr(e)
		}
		ss, err := queryStatus(s)
		if err != nil {
			return err
		}
		if ss.CurrentState == serviceStopPending || ss.CurrentState == serviceStopped {
			return ErrNotRunning
		}
		// It starts, and may have read its settings already.
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

// reloadErr maps ControlService's error for a parameter change request.
func reloadErr(err error) error {
	switch {
	case errors.Is(err, syscall.Errno(errInvalidServiceControl)):
		return ErrNoReload // running, and does not accept the request
	case errors.Is(err, syscall.Errno(errServiceNotActive)):
		return ErrNotRunning
	}
	return scmErr("ControlService", err)
}

// stopAndWait asks the service to stop and waits until it has. A service
// still starting cannot take the request yet (it accepts stop once
// running), so the request is repeated until it is taken.
func stopAndWait(ctx context.Context, s scHandle) error {
	for {
		var st serviceStatus
		r, _, e := procControlService.Call(uintptr(s), serviceControlStop, uintptr(unsafe.Pointer(&st)))
		if r != 0 || errors.Is(e, syscall.Errno(errServiceNotActive)) {
			break
		}
		if !errors.Is(e, syscall.Errno(errServiceCannotAcceptCtrl)) {
			return scmErr("ControlService", e)
		}
		ss, err := queryStatus(s)
		if err != nil {
			return err
		}
		if ss.CurrentState == serviceStopPending || ss.CurrentState == serviceStopped {
			break
		}
		if ss.CurrentState != serviceStartPending {
			return scmErr("ControlService", e) // running, but does not take stop
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	for {
		ss, err := queryStatus(s)
		if err != nil {
			return err
		}
		if ss.CurrentState == serviceStopped {
			return nil
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

func queryStatus(s scHandle) (serviceStatusProcess, error) {
	var st serviceStatusProcess
	var need uint32
	r, _, e := procQueryServiceStatusEx.Call(uintptr(s), scStatusProcessInfo, uintptr(unsafe.Pointer(&st)),
		unsafe.Sizeof(st), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return st, scmErr("QueryServiceStatusEx", e)
	}
	return st, nil
}

func exitCode(st *serviceStatus) uint32 {
	if st.Win32ExitCode == errServiceSpecificError {
		return st.ServiceSpecificExitCode
	}
	return st.Win32ExitCode
}

func query(ctx context.Context, scope Scope, name string) (Info, error) {
	if scope != System {
		return Info{}, fmt.Errorf("%w (Windows has no per-user services; use sys/autostart)", ErrUnsupported)
	}
	m, err := openSCM(scManagerConnect)
	if err != nil {
		return Info{}, err
	}
	defer m.close()
	s, err := openService(m, name, serviceQueryStatus|serviceQueryConfig)
	if errors.Is(err, ErrNotInstalled) {
		return Info{State: NotInstalled}, nil
	}
	if err != nil {
		return Info{}, err
	}
	defer s.close()
	st, err := queryStatus(s)
	if err != nil {
		return Info{}, err
	}
	var in Info
	switch st.CurrentState {
	case serviceRunning, servicePaused, serviceContinuePending, servicePausePending:
		in.State = Running
	case serviceStartPending:
		in.State = Starting
	case serviceStopPending:
		in.State = Stopping
	default:
		in.State = Stopped
		code := exitCode(&st.serviceStatus)
		in.ExitCode, in.ExitKnown = int(int32(code)), true
		if code != 0 && code != 1077 { // ERROR_SERVICE_NEVER_STARTED
			in.State = Failed
		}
		if code == 1077 {
			in.ExitKnown, in.ExitCode = false, 0
		}
	}
	if in.State != Stopped && in.State != Failed {
		in.PID = int(st.ProcessID)
	}
	in.AutoStart, err = autoStart(s)
	return in, err
}

func autoStart(s scHandle) (bool, error) {
	var need uint32
	procQueryServiceConfigW.Call(uintptr(s), 0, 0, uintptr(unsafe.Pointer(&need)))
	if need == 0 || need > 64<<10 {
		return false, errors.New("service: QueryServiceConfig: bad size")
	}
	buf := make([]uintptr, (need+uint32(unsafe.Sizeof(uintptr(0)))-1)/uint32(unsafe.Sizeof(uintptr(0))))
	r, _, e := procQueryServiceConfigW.Call(uintptr(s), uintptr(unsafe.Pointer(&buf[0])), uintptr(need), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return false, scmErr("QueryServiceConfig", e)
	}
	qc := (*queryServiceConfig)(unsafe.Pointer(&buf[0]))
	return qc.StartType == serviceAutoStart, nil
}

// checkWinExecSafe returns nil when the program is under Program Files,
// whose locations come from the registry's 64-bit view, not from the
// environment.
func checkWinExecSafe(p string) error {
	var roots []string
	for _, v := range []string{"ProgramFilesDir", "ProgramFilesDir (x86)", "ProgramFilesDir (Arm)", "ProgramW6432Dir"} {
		if s, err := regString64(win32.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion`, v); err == nil && s != "" {
			roots = append(roots, s)
		}
	}
	root := winRootOf(p, roots)
	if root == "" {
		return fmt.Errorf("%w: %s is not under Program Files (%s)", ErrUnsafeExec, p, strings.Join(roots, ", "))
	}
	// Installers sometimes give users write access to their folder, so
	// the file and every folder up to the root are checked: no reparse
	// point (a junction or link could lead anywhere) and no entry that
	// lets other users change it.
	for cur := p; ; {
		if err := checkWinItem(cur); err != nil {
			return err
		}
		if len(cur) <= len(root) {
			return nil
		}
		cur = cur[:strings.LastIndexByte(cur, '\\')]
	}
}

var (
	procGetNamedSecurityInfoW = advapi32.Proc("GetNamedSecurityInfoW")
	procLocalFree             = kernel32.Proc("LocalFree")
)

func checkWinItem(p string) error {
	attrs, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(p))
	if err != nil {
		return fmt.Errorf("service: checking the program: %s: %w", p, err)
	}
	const fileAttributeReparsePoint = 0x400
	if attrs&fileAttributeReparsePoint != 0 {
		return fmt.Errorf("%w: %s is a link or junction", ErrUnsafeExec, p)
	}
	acl, owner, err := fileSecurity(p)
	if err != nil {
		return fmt.Errorf("service: checking the program: %s: %w", p, err)
	}
	// The owner may always rewrite the DACL.
	if o, err := sidString(owner); err != nil || !winTrustedSIDs[o] || o == "S-1-3-0" {
		return fmt.Errorf("%w: %s is owned by %s, not SYSTEM, Administrators or TrustedInstaller", ErrUnsafeExec, p, o)
	}
	if acl == nil {
		return fmt.Errorf("%w: %s has no access control list", ErrUnsafeExec, p)
	}
	writers, err := aclWriters(acl)
	if err != nil {
		return fmt.Errorf("service: checking the program: %s: %w", p, err)
	}
	if len(writers) > 0 {
		return fmt.Errorf("%w: %s can be changed by %s", ErrUnsafeExec, p, strings.Join(writers, ", "))
	}
	return nil
}

// fileSecurity returns copies of the file's DACL (nil for a NULL DACL,
// which gives everyone full access) and owner SID.
func fileSecurity(p string) (dacl, owner []byte, err error) {
	pp, err := utf16p(p)
	if err != nil {
		return nil, nil, err
	}
	const seFileObject = 1
	const ownerSecurityInformation, daclSecurityInformation = 1, 4
	var d, o *byte // point into the security descriptor, not Go memory
	var sd uintptr
	r, _, _ := procGetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(pp)), seFileObject,
		ownerSecurityInformation|daclSecurityInformation,
		uintptr(unsafe.Pointer(&o)), 0, uintptr(unsafe.Pointer(&d)), 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return nil, nil, syscall.Errno(r)
	}
	defer procLocalFree.Call(sd)
	if o != nil {
		n := 8 + 4*int(*(*byte)(unsafe.Add(unsafe.Pointer(o), 1))) // SID.SubAuthorityCount
		owner = append([]byte(nil), unsafe.Slice(o, n)...)
	}
	if d != nil {
		size := *(*uint16)(unsafe.Add(unsafe.Pointer(d), 2)) // ACL.AclSize
		dacl = append([]byte(nil), unsafe.Slice(d, size)...)
	}
	return dacl, owner, nil
}

// Registry helpers. win32 has REG_SZ and DWORD reads and REG_SZ writes;
// the service needs REG_MULTI_SZ and REG_EXPAND_SZ, and the 64-bit view.

const (
	regSZ        = 1
	regExpandSZ  = 2
	regDWORD     = 4
	regMultiSZ   = 7
	keySetValue  = 0x0002
	keyWow6464   = 0x0100
	rrfRtRegSZ   = 0x00000002
	rrfSubkey64  = 0x00010000
	errMoreData  = 234
	regMaxString = 64 << 10
)

func isNotFound(err error) bool { return errors.Is(err, syscall.Errno(errFileNotFound)) }

func utf16Bytes(s string) []byte {
	u, _ := syscall.UTF16FromString(s)
	return unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
}

func regSetValue(root win32.HKEY, key, name string, typ uint32, data []byte) error {
	kp, err := utf16p(key)
	if err != nil {
		return err
	}
	np, err := utf16p(name)
	if err != nil {
		return err
	}
	var h win32.HKEY
	r, _, _ := procRegCreateKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), 0, 0, 0,
		keySetValue|keyWow6464, 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return syscall.Errno(r)
	}
	defer procRegCloseKey.Call(uintptr(h))
	var dp *byte
	if len(data) > 0 {
		dp = &data[0]
	}
	r, _, _ = procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(np)), 0, uintptr(typ), uintptr(unsafe.Pointer(dp)), uintptr(len(data)))
	runtime.KeepAlive(data)
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regSetString(root win32.HKEY, key, name, s string) error {
	if strings.ContainsRune(s, 0) {
		return syscall.EINVAL
	}
	return regSetValue(root, key, name, regSZ, utf16Bytes(s))
}

func regSetMulti(root win32.HKEY, key, name string, ss []string) error {
	for _, s := range ss {
		if s == "" || strings.ContainsRune(s, 0) {
			return syscall.EINVAL // an empty string would end the list
		}
	}
	u := encodeMultiSZ(ss)
	return regSetValue(root, key, name, regMultiSZ, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2))
}

func regDeleteValue(root win32.HKEY, key, name string) error {
	kp, err := utf16p(key)
	if err != nil {
		return err
	}
	np, err := utf16p(name)
	if err != nil {
		return err
	}
	var h win32.HKEY
	r, _, _ := procRegOpenKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), 0, keySetValue|keyWow6464, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return syscall.Errno(r)
	}
	defer procRegCloseKey.Call(uintptr(h))
	r, _, _ = procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(np)))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// regKeyExists reports whether key exists. Any failure other than "not
// found" (such as a key whose ACL shuts out administrators) is an error,
// so a caller does not treat someone else's key as absent.
func regKeyExists(root win32.HKEY, key string) (bool, error) {
	kp, err := utf16p(key)
	if err != nil {
		return false, err
	}
	const keyQueryValue = 0x0001
	var h win32.HKEY
	r, _, _ := procRegOpenKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), 0, keyQueryValue|keyWow6464, uintptr(unsafe.Pointer(&h)))
	switch r {
	case 0:
		procRegCloseKey.Call(uintptr(h))
		return true, nil
	case errFileNotFound:
		return false, nil
	}
	return false, syscall.Errno(r)
}

func regDeleteTree(root win32.HKEY, key string) error {
	if err := win32.RegDeleteTree(root, key); err != nil && !isNotFound(err) {
		return err
	}
	kp, err := utf16p(key)
	if err != nil {
		return err
	}
	r, _, _ := procRegDeleteKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), keyWow6464, 0)
	if r != 0 && r != errFileNotFound {
		return syscall.Errno(r)
	}
	return nil
}

// regString reads a REG_SZ value.
func regString(root win32.HKEY, key, name string) (string, error) {
	return regGetString(root, key, name, 0)
}

// regString64 reads a REG_SZ value from the 64-bit registry view, also
// from a 32-bit process.
func regString64(root win32.HKEY, key, name string) (string, error) {
	return regGetString(root, key, name, rrfSubkey64)
}

func regGetString(root win32.HKEY, key, name string, flags uint32) (string, error) {
	kp, err := utf16p(key)
	if err != nil {
		return "", err
	}
	np, err := utf16p(name)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 256)
	for {
		n := uint32(len(buf) * 2)
		r, _, _ := procRegGetValueW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), uintptr(unsafe.Pointer(np)),
			uintptr(rrfRtRegSZ|flags), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		switch {
		case r == 0:
			return syscall.UTF16ToString(buf), nil
		case r == errMoreData && n <= regMaxString:
			buf = make([]uint16, n/2+1)
		default:
			return "", syscall.Errno(r)
		}
	}
}
