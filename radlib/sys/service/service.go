package service

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Scope says whose service manager runs the service.
type Scope int

const (
	// User runs the service as the current user while they are logged in:
	// a systemd user unit (~/.config/systemd/user) or a launchd agent
	// (~/Library/LaunchAgents). On Windows it is a task of the Task
	// Scheduler that starts at logon (experimental, new in 0.6; see the
	// package documentation for what a task cannot do). The zero value.
	User Scope = iota
	// System runs the service from boot for the whole machine: a systemd
	// system unit (/etc/systemd/system), a launchd daemon
	// (/Library/LaunchDaemons) or a Windows service. Needs root or an
	// administrator; without, calls return ErrNeedsElevation.
	System
)

// String returns "user" or "system".
func (s Scope) String() string {
	switch s {
	case User:
		return "user"
	case System:
		return "system"
	}
	return "Scope(" + strconv.Itoa(int(s)) + ")"
}

// StartMode says when the manager starts the service.
type StartMode int

const (
	// StartAuto starts the service at boot (System) or login (User). The
	// zero value.
	StartAuto StartMode = iota
	// StartManual starts the service only on Start, or on a connection to
	// a Listen socket.
	StartManual
)

// Restart says when the manager restarts the service after it exits.
type Restart int

const (
	// RestartOnFailure restarts after a non-zero exit or a crash. The zero
	// value. A Windows logon task is not restarted.
	RestartOnFailure Restart = iota
	// RestartAlways restarts after any exit except Stop. On Windows it is
	// the same as RestartOnFailure, as the SCM never restarts a service
	// that stopped cleanly, and a Windows User service refuses it
	// (ErrUnsupported).
	RestartAlways
	// RestartNever leaves the service stopped.
	RestartNever
)

// DefaultRestartDelay is the wait before a restart when Config.RestartDelay
// is zero.
const DefaultRestartDelay = 5 * time.Second

// MaxRestartDelay is the longest Config.RestartDelay accepted.
const MaxRestartDelay = 24 * time.Hour

// DefaultStopTimeout is how long Run tells the manager a stop may take
// when RunOptions.StopTimeout is zero.
const DefaultStopTimeout = 20 * time.Second

// Config describes a service to install. Install copies it.
type Config struct {
	// Name identifies the service: the unit name (Name + ".service"), the
	// launchd label, the SCM service name and the event log source.
	// Required. 1 to 128 bytes of ASCII letters, digits, '.', '-', '_',
	// starting with a letter or digit ("org.example.SyncD"); anything
	// else is a *ConfigError.
	Name string
	// DisplayName is shown in services.msc (Windows). Empty means Name.
	// At most 256 bytes, no control characters.
	DisplayName string
	// Description is shown by systemctl status and services.msc. At most
	// 2048 bytes, no control characters.
	Description string
	// Exec is the program and its first arguments. Empty means this
	// executable (for User scope, the AppImage inside an AppImage; a
	// System service from an AppImage needs Exec set). Exec[0] must be an
	// absolute path, and should be the program itself: the System scope
	// check looks at Exec[0] only, not at a script an interpreter runs.
	//
	// On macOS that check accepts a program the admin group can write, as
	// one in /Applications, which any program running as an admin user can
	// then replace without a password, and it runs as root (or Account) at
	// the next start. For the stricter rule install it under
	// /Library/PrivilegedHelperTools; see "macOS: folders the admin group
	// can write" in the package documentation.
	Exec []string
	// Args are appended to Exec.
	Args []string
	// Scope says whose service manager runs the service. The zero value
	// is User.
	Scope Scope
	// Start says when the manager starts the service. The zero value is
	// StartAuto.
	Start StartMode
	// Restart says when the manager restarts the service. The zero value
	// is RestartOnFailure.
	Restart Restart
	// RestartDelay is the wait before a restart. Zero means
	// DefaultRestartDelay; at most MaxRestartDelay. launchd rounds up to
	// whole seconds.
	RestartDelay time.Duration
	// Env adds "KEY=value" entries to the service's environment. Nothing
	// else is inherited from the installing process. KEY is ASCII
	// letters, digits and '_', not starting with a digit; each key once.
	// A Windows User service cannot have any (ErrUnsupported).
	Env []string
	// WorkingDir is the service's working directory, an absolute path.
	// Empty means the manager's default (/ for systemd and launchd,
	// System32 on Windows). On Windows it reaches only programs that call
	// Run.
	WorkingDir string
	// Account runs a System service as another account. Empty means root
	// (Linux, macOS) or LocalSystem (Windows). Linux and macOS: a user
	// name. Windows: "LocalSystem", `NT AUTHORITY\LocalService`,
	// `NT AUTHORITY\NetworkService` or `NT SERVICE\<Name>` (a virtual
	// account); accounts that need a password are refused. Must be empty
	// for User scope.
	Account string
	// Notify says the program reports readiness through Run (systemd
	// Type=notify). Leave false for programs that do not use Run: systemd
	// kills a Type=notify service that never reports ready when its start
	// timeout (90 s by default) runs out.
	Notify bool
	// Reload says the program takes reload requests: it calls Run with
	// RunOptions.OnReload, or handles SIGHUP (Unix) or a parameter
	// change (Windows) itself. Reload, "systemctl reload" and the like
	// then ask it to read its settings again. Leave it false for other
	// programs: SIGHUP ends a program that does not handle it.
	//
	// On systemd 253 and later a service that also sets Notify is
	// Type=notify-reload, so a reload is finished when OnReload has
	// returned (a program that does not use Run must send RELOADING=1
	// with MONOTONIC_USEC, and READY=1). It counts as failed after the
	// start timeout (TimeoutStartSec, 90 s by default), though OnReload
	// goes on; Notifier.ExtendTimeout asks for more time. Otherwise the
	// unit sends SIGHUP with an ExecReload line, and a reload can count
	// as finished as soon as the signal is sent. Set Notify too, so that
	// systemd sends no request before the program is ready for it.
	//
	// launchd has no reload command: on macOS the setting is noted in
	// the plist, and Reload sends the signal. Windows has no such
	// setting: a program that calls Run with OnReload tells the SCM that
	// it takes the request.
	//
	// Experimental: new in 0.4.
	Reload bool
	// Listen asks the manager to open sockets and start the service on the
	// first connection: a systemd .socket unit, or the Sockets of a
	// launchd job (experimental on macOS, new in 0.6). Install returns
	// ErrUnsupported on Windows when it is set. The service reads the
	// sockets with InheritedSockets. On macOS abstract ("@name") sockets
	// do not exist, a socket path is at most 103 bytes, and launchd starts
	// a job with a Unix socket as soon as it loads it, without waiting for
	// a connection.
	Listen []Listen
	// LogPath is the file launchd writes the service's stdout and stderr
	// to, an absolute path. Empty means ~/Library/Logs/<Name>.log (User)
	// or /Library/Logs/<Name>.log (System), or no log for a System
	// service with an Account (launchd opens the file as that account,
	// so give a path it can write). For a System service without an
	// Account, launchd opens it as root, so its folder must pass the same
	// check as the program (see AllowWritableExec). macOS only, ignored
	// elsewhere.
	//
	// That check accepts a folder the admin group can write, where any
	// program running as an admin user can, without a password, put a
	// link that has root append the output to another file; the default
	// for a System service is not checked at all, and /Library/Logs may
	// be such a folder. For the stricter rule set a file under /var/log;
	// see "macOS: folders the admin group can write" in the package
	// documentation.
	LogPath string
	// Systemd holds extra "Key=value" lines for the [Service] section,
	// such as "WatchdogSec=30". Each is checked for line breaks and
	// control characters, and may not end in a backslash (a systemd line
	// continuation). Keys the package sets itself, keys starting with
	// "Exec", keys that load an environment, mount paths or images over
	// the program or change the root (EnvironmentFile, BindPaths,
	// RootImage, ...), StandardInput, and file outputs for StandardOutput
	// and StandardError are refused. Other lines are written as given:
	// like Exec, they are trusted program configuration, and the System
	// scope checks do not look at what they name. Linux only, ignored
	// elsewhere.
	Systemd []string
	// Launchd holds extra plist keys merged into the job ("Nice": 5).
	// Keys the package sets itself, Program, BundleProgram and
	// RootDirectory are refused. macOS only, ignored elsewhere.
	Launchd map[string]any
	// AllowWritableExec turns off the System-scope check that the program
	// and its folders (and on macOS the LogPath folder) can be changed
	// only by root or administrators. For tests and development: it lets
	// other users run code as root.
	AllowWritableExec bool
}

// Listen is one socket that the service manager opens for the service.
type Listen struct {
	// Name is the name the service sees in Socket.Name. Empty means
	// Config.Name. Same characters as Config.Name. On Linux all entries
	// must have the same Name.
	Name string
	// Network is "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6", "unix" or
	// "unixgram". With no host, "tcp" and "udp" listen on both address
	// families, the 4 and 6 forms on one only.
	Network string
	// Address is "127.0.0.1:8080", ":8080" or "[::1]:8080" for the IP
	// networks, and an absolute socket path or "@name" (abstract) for the
	// unix networks.
	Address string
}

// State is a service's run state.
type State int

const (
	// NotInstalled means there is no service of that name.
	NotInstalled State = iota
	// Stopped means the service is installed and not running.
	Stopped
	// Starting means the manager is starting the service.
	Starting
	// Running means the service is running.
	Running
	// Stopping means the manager is stopping the service.
	Stopping
	// Failed means the service stopped after a failure; Info.ExitCode
	// says how, when Info.ExitKnown.
	Failed
)

var stateNames = [...]string{"not installed", "stopped", "starting", "running", "stopping", "failed"}

// String returns the state in lower case words, such as "not installed".
func (s State) String() string {
	if s >= 0 && int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "State(" + strconv.Itoa(int(s)) + ")"
}

// Info is what Query reports.
type Info struct {
	State State
	// PID is the main process ID; 0 when not running or not known, which a
	// Windows User service's always is.
	PID int
	// AutoStart says StartAuto is in effect.
	AutoStart bool
	// ExitCode is the last exit code, valid when ExitKnown.
	ExitCode int
	// ExitKnown says ExitCode holds the last exit code.
	ExitKnown bool
}

// Errors returned by the manage side. Each function documents which it
// returns.
var (
	// ErrUnsupported is returned where the platform, scope or field is not
	// supported. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("service: not supported on this system")
	// ErrNotInstalled is returned for a service that does not exist.
	ErrNotInstalled = errors.New("service: not installed")
	// ErrExists is returned for a service definition this package did not
	// write: Install and Uninstall leave it alone.
	ErrExists = errors.New("service: exists and was not installed by this package")
	// ErrNeedsElevation is returned when the call needs root or an
	// administrator. It matches fs.ErrPermission.
	ErrNeedsElevation = fmt.Errorf("service: needs root or administrator rights: %w", fs.ErrPermission)
	// ErrNoReload is returned by Reload for a service that does not take
	// reload requests.
	//
	// Experimental: new in 0.4.
	ErrNoReload = errors.New("service: does not take reload requests")
	// ErrNotRunning is returned by Reload for a service that is not
	// running, or is stopping. It reads its settings at the next start.
	//
	// Experimental: new in 0.4.
	ErrNotRunning = errors.New("service: not running")
	// ErrUnsafeExec is returned by Install for a System service whose
	// program could be changed by users other than root or administrators.
	ErrUnsafeExec = errors.New("service: program can be changed by users other than root or administrators")
)

// ConfigError reports an invalid Config field or argument.
type ConfigError struct {
	// Field is the Config field, such as "Name" or "Env[2]".
	Field string
	// Reason says what is wrong.
	Reason string
}

func (e *ConfigError) Error() string {
	return "service: invalid " + e.Field + ": " + e.Reason
}
