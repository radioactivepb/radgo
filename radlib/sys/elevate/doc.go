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
// nosuid, FUSE or user-owned mount; on Windows it must be an .exe (with
// a PE header) on a fixed drive, named by its own final path (no short
// names, links or junctions), whose file, folder and every folder above
// it only SYSTEM, Administrators and TrustedInstaller can change or own,
// such as Program Files; an existing <name>.exe.manifest or .config
// beside it must be admin-only too, and a <name>.exe.local is refused.
// DLLs the program loads from its own folder must also be admin-only:
// the rule checks the folder, not each file in it. On Windows, Start holds the program and its
// folders open, sharing read only, from the check until the helper has
// answered, so nothing on the path can be replaced in between. So a per-user install (app/install), a program in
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
//   - Bound every count, size and loop, and respect ctx: when the caller
//     goes away, Serve cancels it and exits 5 s later regardless.
//
// Serve refuses to start with GODEBUG set, clears the environment and
// sets a fixed one, sets the working folder to / (System32 on Windows)
// and the umask to 022. On Linux its stdout goes to stderr: print
// diagnostics there, never to files. On Windows the helper runs hidden
// with a console of its own, so diagnostics are not seen; return errors
// over the channel instead.
//
// # Windows
//
// Start creates two one-way pipes, \\.\pipe\radlib-elevate-<32 random
// hex digits> to the helper and the same name with "-r" back, each open
// only to the user and Administrators, local clients only, one
// instance. It then runs ShellExecuteEx with the "runas" verb on the
// checked path, with HelperArg and the pipe name as arguments, and
// checks that the started process runs that path
// (QueryFullProcessImageNameW), that it is the client of both pipes,
// and that its first frame names its own process ID. The helper accepts
// only a pipe name of exactly that form, opens both pipes so the caller
// can identify it but not act as it (SECURITY_IDENTIFICATION), and
// exits when the caller's process ends.
// A 32-bit program on 64-bit Windows sees System32 redirected, so a
// helper there is refused: use Program Files. The Windows backend needs
// Go 1.25 or later; built with Go 1.24, Start returns ErrUnsupported.
//
// # The channel
//
// Frames are a 4-byte big-endian length and a JSON object of at most
// Server.MaxMessage bytes (Options.MaxMessage the other way). The helper
// speaks first with its protocol version and process ID; then the caller
// sends one call at a time and the helper answers with progress reports
// and one result. A frame that breaks the rules (too large, empty, not a
// JSON object, unknown fields or kind, an unknown command, a second call
// before the result, a call ID that does not increase) ends the session.
// The helper exits when the channel closes, when the caller exits, after
// Server.IdleTimeout without a call, and takes no new call after
// Server.MaxLifetime. Nothing stays running and nothing is installed.
//
// # Status
//
// Experimental: new in 0.3, not yet run on real machines (0.3 smoke
// list). This build supports Linux (pkexec) and Windows (UAC); macOS
// returns ErrUnsupported.
package elevate
