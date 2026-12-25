// Package elevate runs a helper program with administrator rights
// through the platform's own prompt, and talks to it over a private
// channel: polkit's pkexec on Linux, User Account Control on Windows,
// Authorization Services on macOS. The helper is usually the same
// program started with HelperArg; main calls Serve when IsHelper says so.
//
// What the user sees: on Linux the desktop's polkit dialog
// ("Authentication is needed to run /usr/lib/pad/pad as the super
// user"); on Windows the UAC dialog with the program's name and
// publisher ("Unknown publisher" when it is not signed); on macOS the
// password dialog naming the calling app, with Options.Prompt. The
// library never shows a prompt of its own and never sees a password.
// With no desktop polkit agent, pkexec may ask on the terminal or give
// ErrDenied.
//
// # Who can call the helper
//
// Your helper's commands can be called by any program the user runs,
// once the user approves your app's prompt. Each command must be one you
// would let such a program run, with any arguments. Caller says who
// asked, for messages only; it is not proof of anything.
//
// # Where the helper must live
//
// Start refuses a helper that the user, or any program the user runs,
// could change (ErrInsecurePath): on Linux and macOS the file and every
// folder above it must be owned by root and not writable by group or
// others, the file must not be setuid or setgid, and it must not be on a
// nosuid, FUSE or user-owned mount (on macOS also no network volume, and
// no access list on the way that lets anyone but root change something;
// see "macOS" for where that leaves); on Windows it must be an .exe (with
// a PE header) on a fixed drive, named by its own final path (no short
// names, links or junctions), whose file, folder and every folder above
// it only SYSTEM, Administrators and TrustedInstaller can change or own,
// such as Program Files; an existing <name>.exe.manifest or .config
// beside it must be admin-only too, and a <name>.exe.local is refused.
// DLLs the program loads from its own folder must also be admin-only:
// the rule checks the folder, not each file in it. On Windows, Start holds the program and its
// folders open, sharing read only, from the check until the helper has
// answered, so nothing on the path can be replaced in between. An
// external USB hard disk counts as a fixed drive on Windows, and its
// owners and access lists may have been written on another PC, so they
// prove little there: never point Path at a drive the user can plug in,
// and install the helper under Program Files. So a per-user install (app/install), a program in
// Downloads or the temporary folder, an AppImage and an app the user
// dragged into /Applications cannot elevate. There is no way around it:
// a root prompt for a file any program can swap is a root prompt for
// that program. (On Linux, POSIX ACL entries are capped by the group
// bits the check reads.)
//
// # Writing a helper
//
// Put the helper first in main, before flags, settings, logging or crash
// setup, so nothing of the app runs with administrator rights by
// accident. app/settings, app/logging, app/crash and app/instance refuse
// to run in a helper process.
//
//	func main() {
//		if elevate.IsHelper(os.Args) {
//			err := elevate.Serve(context.Background(), &elevate.Server{
//				Commands: map[string]elevate.Handler{"reset-spool": resetSpool},
//			})
//			if err != nil {
//				fmt.Fprintln(os.Stderr, err)
//				os.Exit(1)
//			}
//			os.Exit(0)
//		}
//		// ... the app
//	}
//
// The rules for commands:
//   - Keep the set small and fixed. There are no built-in commands, and
//     there must be no "run this", "copy this" or "write this" command.
//   - Treat every request as hostile input. Take privileged targets from
//     constants; let a request choose among fixed actions and carry
//     bounded numbers and short names, checked before use.
//   - Take paths only under a fixed root and open them with os.OpenRoot,
//     so ".." and symbolic links cannot leave it. Never accept a path
//     into another user's files.
//   - Never pass request data to a program as a command line, and never
//     through a shell.
//   - Never read or write the user's profile, home or temporary folders
//     (%APPDATA%, %LOCALAPPDATA%, HKCU, ~): the user can plant links
//     there. Send results back over the channel and let the caller write
//     them.
//   - The helper's own temporary folder (/tmp, or C:\Windows\Temp) is
//     shared: any user can create names in it. Use os.CreateTemp or
//     os.MkdirTemp there, never a fixed name.
//   - Write a file that must stay whole through a temporary file beside
//     it and a rename (sys/atomicfile): a caller that closes the channel
//     ends the helper, also in the middle of a write.
//   - Package init functions and package-level variables run before main,
//     so before Serve resets the environment. Nothing they do in the
//     helper program, or in a package it imports, may depend on the
//     environment, start a program or open a file.
//   - Bound every count, size and loop, and respect ctx: when the caller
//     goes away, Serve cancels it and exits 5 s later regardless.
//
// Serve refuses to start with GODEBUG set, clears the environment and
// sets a fixed one, sets the working folder to / (System32 on Windows)
// and the umask to 022. On Linux and macOS it also lifts the caller's limits on
// file size, CPU time and memory, sets the default stack limit and turns
// core dumps off (and refuses to start where root may not do that); the
// limit on open files stays the caller's, so an open can fail. It leaves
// the caller's terminal, which then cannot stop or kill it. Its stdout
// there goes to stderr: print diagnostics to it, never to files. On
// Windows the helper runs hidden with a console of its own, so
// diagnostics are not seen; return errors over the channel instead.
//
// # Windows
//
// Start creates two one-way pipes, \\.\pipe\radlib-elevate-<32 random
// hex digits> to the helper and the same name with "-r" back, each
// owned by the user who runs the app and open only to that user and
// Administrators, local clients only, one instance. It then runs
// ShellExecuteEx with the "runas" verb on the checked path, with HelperArg and the pipe name with that user's SID as
// arguments, and checks that the started process runs that path
// (QueryFullProcessImageNameW), that it is the client of both pipes,
// and that its first frame names its own process ID. The helper accepts
// only an argument of exactly that form, opens both pipes so the caller
// can identify it but not act as it (SECURITY_IDENTIFICATION), refuses
// them unless that user owns both, and exits when the caller's process
// ends. So another account that makes pipes of the same name, once the
// app has gone while the prompt was open, is not served. When an
// administrator approves the prompt with their own account, the helper
// runs as that account; if Windows does not let it open the user's
// process, the closed pipes end it. The owner is still checked: it is the app's user, not the
// administrator.
//
// The app and its helper must agree on this argument. Both have the owner
// check, or neither: if only one of them is built with radgo 0.7 or later,
// the helper refuses to start, and after the prompt Start returns an error
// that says that the helper exited before it answered. This happens when a
// separate helper program is not updated with the app, and when an update
// replaces the program file while the old app still runs: restart the app
// first.
//
// A 32-bit program on 64-bit Windows sees System32 redirected, so a
// helper there is refused: use Program Files. The Windows backend needs
// Go 1.25 or later; built with Go 1.24, Start returns ErrUnsupported.
//
// # macOS
//
// Start asks for the right system.privilege.admin and then runs the
// helper with AuthorizationExecuteWithPrivileges. Apple has deprecated
// that function since macOS 10.7 but offers nothing else that works
// without a signed, installed helper tool. It is looked up when Start
// runs: on a macOS release without it Start returns ErrUnsupported. It
// does not work in an app that uses the App Sandbox.
//
// Members of the admin group, which is what most Mac users are, may
// change /Applications without a password, so Start refuses a helper
// anywhere in it, an app's own executable included. Put the helper, by
// an installer package, in a folder of its own that root owns, such as
// "/Library/Application Support/<app>" or /Library/PrivilegedHelperTools,
// and name it in Options.Path.
//
// macOS keeps nothing of the approval: every Start asks again. It has no
// way to take the dialog down, so when ctx ends first the dialog stays
// until the user answers it, and the answer then starts nothing. A
// failed start (a helper that ends before its first frame, or a system
// tool that cannot run it) leaves an entry in the process table until
// this program exits. While macOS starts the helper, for a moment once
// the dialog is answered, C code in this program sees a short
// environment and starting other programs waits.
//
// The system starts the helper as root with the caller's environment,
// real user ID and terminal. Start hands over a short environment, but
// another program could start the helper through a dialog of its own. So
// Serve, still first in main, starts the program again in place: as root
// in every respect, in a session of its own, with a fixed environment,
// signals at their defaults and only stdin, stdout and stderr open. Until then package variables and
// init functions have run with the caller's environment, twice in all.
//
// # The channel
//
// Frames are a 4-byte big-endian length and a JSON object of at most
// Server.MaxMessage bytes (Options.MaxMessage the other way). The helper
// speaks first with its protocol version and process ID; then the caller
// sends one call at a time and the helper answers with progress reports
// and one result. A frame that breaks the rules (too large, empty, not a
// JSON object, an unknown, repeated or differently spelled field, an
// unknown kind, an unknown command, a second call
// before the result, a call ID that does not increase) ends the session. Only
// the helper's first frame may have fields that the caller does not know, as
// a helper built with a later version of this package may send; one with
// another protocol version makes Start fail with ErrVersion.
// The helper exits when the channel closes, when the caller exits, after
// Server.IdleTimeout without a call, and takes no new call after
// Server.MaxLifetime. Nothing stays running and nothing is installed.
//
// # Status
//
// Experimental: no program uses it yet, and the channel between app and
// helper may still change.
//
// A security audit read the package in 0.7. On macOS a person has approved
// and cancelled the real dialog. On Windows 11 a person has approved the
// real prompt, and in 0.4 answered No to it, which was reported as
// cancelled. On KDE Plasma 6.8 (polkit 127) the real prompt was tried with
// 0.5: with the right password the helper ran as root, and Cancel arrived
// as ErrDenied, not ErrCancelled, because KDE's agent does not tell polkit
// that the user cancelled. Wrong passwords, a session without a polkit
// agent and GNOME's prompt have not been tried. That the Windows helper checks
// who owns the pipes, new in 0.7, has run in tests only, not yet behind a
// prompt that a person approved.
package elevate
