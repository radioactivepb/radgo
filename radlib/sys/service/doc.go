// Package service runs a program as a background service under the
// platform's service manager, and installs, removes, starts, stops and
// queries services.
//
// It has two sides. The run side is used inside the service process: Run
// gives the program a context that is cancelled when the manager asks it
// to stop, and a Notifier to report readiness, status text, watchdog pings
// and longer start or stop times. NewLogHandler returns a slog.Handler that
// writes to the manager's log. The manage side (Install, Uninstall, Start,
// Stop, Reload, Query) writes and drives service definitions.
//
// Use sys/autostart instead to open an interactive program once at login:
// it has no stop or status. On macOS both write to
// ~/Library/LaunchAgents, so give the service its own name, such as the
// app ID plus a suffix ("org.example.Sync.agent").
//
// # Run side
//
//	func main() {
//		err := service.Run(func(ctx context.Context, n *service.Notifier) error {
//			slog.SetDefault(slog.New(service.NewLogHandler("org.example.SyncD", nil)))
//			return serve(ctx) // returns when ctx is cancelled
//		}, nil)
//		if err != nil {
//			os.Exit(1)
//		}
//	}
//
// Run also works when the program is started by hand: Ctrl+C then cancels
// the context, so one binary serves both.
//
// # Manage side
//
//	err := service.Install(ctx, service.Config{
//		Name:        "org.example.SyncD",
//		Description: "Keeps Example folders in sync",
//		Args:        []string{"--service"},
//	})
//	err = service.Start(ctx, service.User, "org.example.SyncD")
//	info, err := service.Query(ctx, service.User, "org.example.SyncD")
//	err = service.Uninstall(ctx, service.User, "org.example.SyncD")
//
// # Reload
//
// A service can read its settings again without a restart. Set
// RunOptions.OnReload in the program and Config.Reload when installing
// it; Reload then makes the request, as "systemctl reload" does:
//
//   - systemd sends SIGHUP and, with Config.Notify, waits until OnReload
//     has returned (Type=notify-reload, systemd 253 and later; with an
//     earlier one, or without Notify, an ExecReload line that sends the
//     signal).
//   - launchd has no such command: Reload sends SIGHUP with "launchctl
//     kill".
//   - Windows sends SERVICE_CONTROL_PARAMCHANGE, as "sc control <Name>
//     paramchange" does. A User service there gets an event instead.
//
// The package never asks for rights it does not have. It never prompts,
// never runs pkexec, sudo or UAC, and never asks polkit for interactive
// authorization. A call that needs root or an administrator returns
// ErrNeedsElevation. Getting the rights is the job of a separate helper
// process (see sys/elevate); that helper should build the
// Config from constants in the program, not from data it was sent.
//
// It only overwrites or removes a service definition that carries its own
// marker (a comment line in a systemd unit, an XML comment in a launchd
// plist, a registry value under the Windows service key, the Source of a
// Windows task). Any other
// definition with the same name makes Install return ErrExists.
//
// # System scope safety rules
//
// A System service runs as root or LocalSystem from boot. Install checks:
//
//   - Exec[0] is an absolute path and is never looked up in PATH.
//   - Linux and macOS: the program file and every folder above it are
//     owned by root and cannot be written by group or others (macOS also
//     allows the admin group, and refuses access control list entries
//     that let anyone else change them; a root daemon's LogPath folder
//     is checked the same way; see below what allowing the admin group
//     means). Otherwise ErrUnsafeExec.
//   - Windows: the program is under Program Files (read from the
//     registry, not the environment), and it and every folder above it
//     up to Program Files are owned by SYSTEM, Administrators or
//     TrustedInstaller, are not links or junctions, and have no access
//     entry that lets other users change them. Files an installer made
//     with UAC turned off belong to the user who ran it and are refused
//     until their owner is Administrators.
//     Otherwise ErrUnsafeExec. Exec and Args may not hold '%', which the
//     SCM would expand.
//   - Every string written into a unit, plist or registry value is checked
//     for line breaks and control characters, and command words are
//     quoted, so no field can add a directive or expand a specifier.
//   - The environment is only Config.Env; nothing is copied from the
//     installing process.
//   - Windows accounts that need a password are refused, so the package
//     never handles a credential.
//
// Config.AllowWritableExec turns the program check off for tests.
//
// # macOS: folders the admin group can write
//
// The macOS check is weaker than "only root can change it". Most Mac
// users are in the admin group, and what that group may write, any program
// running as such a user can change without a password prompt. Becoming
// root takes the password; this does not. For a System service:
//
//   - A program anywhere below a folder the admin group can write, as
//     /Applications is, can be replaced that way, also one that root
//     owns: what such a folder holds can be moved aside. The replacement
//     runs as root (or as Config.Account) at the next start.
//   - In a log folder the admin group can write, a link can be put where
//     the log file goes. launchd opens the log of a daemon without an
//     Account as root and follows it, so the service's output is appended
//     to a file that program chose. The default, /Library/Logs, may be
//     such a folder, and Install does not check the default.
//
// Install accepts these all the same: refusing them would refuse apps
// installed the normal way. An app that wants the stricter rule installs
// the service's program, by an installer package, under
// /Library/PrivilegedHelperTools or in a folder of its own under
// "/Library/Application Support" that root owns, names it in Config.Exec,
// and sets Config.LogPath to a file under /var/log. The program's folder
// and the log's, and every folder above them, must then be writable by
// root alone, which "ls -lde" shows; Install does not check this stricter
// rule. sys/elevate does require it of the helper it starts.
//
// A daemon that stays inside its app bundle is what RegisterBundled is for
// (see "Bundled services"): macOS then registers it and asks the user, and
// Install and its checks play no part. Whether macOS refuses to run a
// daemon whose program in the bundle was replaced has not been tested
// here.
//
// # Platforms
//
// Linux needs systemd: User scope writes ~/.config/systemd/user/<Name>.service,
// System scope /etc/systemd/system/<Name>.service, and both talk to
// systemd over D-Bus (the session bus, or $XDG_RUNTIME_DIR/bus, for the
// user manager; the system bus for the system manager). Other init
// systems, and Flatpak or Snap sandboxes, get ErrUnsupported. The unit is
// Type=exec, or Type=notify with Config.Notify; StartAuto enables it for
// default.target (User) or multi-user.target (System). Config.Listen
// writes <Name>.socket, which Install enables and starts; all its
// sockets share one name. It stays open while the service restarts. A
// reinstall that changes an address while the service runs takes effect
// when the service restarts, and until an Install that finds the service
// stopped, the socket then stops and restarts with it (PartOf). If the
// program ends by itself first, Start opens the new address. Install
// refuses with a *ConfigError what systemd would not load: a quote or a
// backslash in Exec[0], or ".." in WorkingDir. A user service
// runs only while the user is logged in (no lingering). As root, User
// scope returns ErrUnsupported: use System. Run speaks sd_notify; InheritedSockets reads
// systemd socket activation; NewLogHandler writes to journald. On a
// denied call (polkit is never asked to prompt) the error is
// ErrNeedsElevation.
//
// macOS writes a launchd agent (~/Library/LaunchAgents, User) or daemon
// (/Library/LaunchDaemons, System, root:wheel 0644) and drives it with
// /bin/launchctl, run by path with an argument list. Install only writes
// the plist: launchd loads it at the next login or boot, or at Start,
// which bootstraps the job into gui/<uid> (user/<uid> without a GUI
// session) or system and kickstarts it. A job that is already loaded
// keeps its old definition until Stop and Start. Stop unloads the job
// (launchctl bootout), as a KeepAlive job that is only killed comes
// straight back. launchd cannot restart on failure without also starting
// the job at load, so a StartManual job is not restarted. Query reads
// "launchctl list", which shows the jobs of the caller's own session:
// for System scope it needs root (ErrNeedsElevation), and over ssh an
// agent loaded in the GUI session may show as Stopped. As root, User scope
// returns ErrUnsupported. stdout and stderr go to Config.LogPath. Run
// handles signals only; launchd has no readiness protocol. Config.Listen
// writes the job's Sockets; InheritedSockets reads them. A job with
// StartManual and TCP or UDP sockets only is loaded by Install, so that the
// sockets listen from then on and a connection starts it, as with systemd.
// Other jobs open their sockets when launchd loads them, at Start or the
// next login or boot. launchd starts a job with a Unix socket as soon as it
// loads it, even with StartManual. macOS 13 and later
// show a "Background Items Added" notice and list the job under Login
// Items, where the user can switch it off; Start then fails with
// launchctl's message.
//
// Windows uses the Service Control Manager for System scope and the Task
// Scheduler for User scope. For System scope Install creates a
// SERVICE_WIN32_OWN_PROCESS service with the program path always quoted,
// marks its registry key, sets the description, Environment and
// recovery actions (restart after RestartDelay, also after a non-zero
// exit), and registers the name as an Application event log source.
// The System scope check accepts only programs under Program Files (the
// folders the registry names, in its 64-bit view), with the access
// checks above: third-party services belong there, and the Windows
// folder has folders any user can write. An event log source of the
// same name that another program registered is used but not changed.
// The SCM has no working folder setting: Run changes to
// Config.WorkingDir, so programs that do not call Run start in System32.
// Run talks to the SCM dispatcher when services.exe started the process
// (it reports a failed main as a service-specific exit code, so recovery
// actions run); NewLogHandler writes to the Application event log.
//
// A Windows User service is a task named <Name>-<the user's SID> that
// starts at the user's logon (StartAuto) with the user's own rights, and
// needs no administrator. It is not a service to the SCM, and a task can
// do less:
//
//   - It is not restarted when it fails or ends; RestartAlways is refused.
//   - Config.Env and Config.Listen are refused, and so is "$(" in Exec,
//     Args and WorkingDir, which the Task Scheduler would expand.
//   - Build the program with "-ldflags -H=windowsgui", or a console
//     window shows while it runs.
//   - Stop and Reload reach a program that calls Run, through two named
//     events, from the logon session it runs in. From another session
//     (ssh, another desktop) Stop ends the process without notice and
//     Reload returns ErrNoReload.
//   - The events are named after the program's path and arguments, so two
//     User services must differ in one of them: with both the same, Stop
//     and Reload of one reach the other too.
//   - Query gives no PID.
//   - No event log source is registered for it, so Event Viewer puts a
//     note of its own before what NewLogHandler writes.
//
// Other systems return ErrUnsupported from Install and friends; Run and
// NewLogHandler still work there, as a plain program.
//
// # Bundled services (macOS)
//
// An app that is signed can instead ship the plist inside its bundle and
// register it with RegisterBundled (SMAppService, macOS 13 and later). The
// plist is written when the app is built, as
// Contents/Library/LaunchAgents/<name>.plist for User scope or
// Contents/Library/LaunchDaemons/<name>.plist for System scope, with
// <name> as its Label and the program as BundleProgram, a path relative to
// the bundle. An app with a daemon must be notarized too.
//
// Nothing is written at run time, macOS names the app in Login Items, and
// the service goes away with the app. InheritedSockets does not return the
// sockets of a bundled plist.
// Start, Stop, Query and Uninstall do not see such a service:
// UnregisterBundled removes it, and QueryBundled says whether the user
// still has to allow it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"),
// but for bundled services, whose names are marked Experimental.
//
// End-to-end tests run against the real service manager on
// GitHub's Linux, macOS and Windows machines. Those of Windows User services
// and of sockets on macOS, both new in 0.6, have also passed on a real
// Windows 11 PC and Mac. A bundled service has not been registered from a
// signed app yet.
package service
