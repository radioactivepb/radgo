// Package install installs a program for the current user, without
// administrator rights, and uninstalls it. The program copies itself (and
// any files it names) to the user's program folder, adds itself to the
// system's menus, registers its file types, and keeps a record of what
// it wrote, so Uninstall removes exactly that.
//
//	if inst, _ := install.Find(app.ID); inst == nil && askUser() {
//		inst, err := install.Install(ctx, &install.Options{App: app})
//		if err != nil { ... }
//		install.Relaunch(inst) // start the installed copy, then exit
//	}
//
// On Linux the AppImage, or the program and its Files for a tarball,
// goes to ~/.local/share/<ID>, with a desktop file in
// ~/.local/share/applications, PNG icons in the hicolor theme, and
// optionally a link in ~/.local/bin. An AppImage counts only when it is
// the one this process runs from: a program started from an AppImage
// terminal inherits that terminal's $APPIMAGE, which Install ignores.
// The downloaded AppImage is moved unless Options.KeepSource is set.
// File types and URL schemes are registered through sys/assoc with the
// installed path. If the user's mimeapps.list cannot be written (on NixOS
// it may be a link into the read-only store), the install completes and
// Installation.DefaultsErr says so.
//
// On Windows the program is copied (the downloaded copy is running) to
// %LOCALAPPDATA%\Programs\<Name>\<Name>.exe, with Options.Files beside
// it. A Start Menu shortcut, and with Options.DesktopShortcut one on the
// Desktop, is written by the shell's own IShellLinkW and carries the
// App.ID as its AppUserModelID, so it matches sys/notify's toasts and
// gives sys/nowplaying's media controls the program's name, when they
// get App.ID as their DesktopEntry. The "Installed apps" entry is a key under
// HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Uninstall\<ID>
// whose Uninstall runs the program with UninstallArg (Options.UninstallArgs
// changes them); the program checks IsUninstall early in main and calls
// Uninstall. The icon shown is the program's own icon resource (app/build);
// App.Icon is not used. A running program cannot be deleted, so Uninstall
// renames the running copy to %TEMP%\radlib-uninstall-<hex>.exe, where
// it stays until Temp is cleaned or a later Install or Uninstall, of any
// program that uses this package, removes it. Reinstalling over a running copy moves
// it aside as app/update does. Programs under Program Files or
// WindowsApps are left alone (ErrManaged).
//
// A setup program installs the program it carries instead of itself:
// Options.Files holds the files, Options.Program names the program among
// them, and Options.Uninstaller the program that "Installed apps" runs
// to uninstall, which calls Uninstall. Both are for Windows only, and
// experimental: new in 0.4. An uninstaller that runs Uninstall is moved
// to %TEMP% as a running program is.
//
// InstallAllUsers and UninstallAllUsers are the same for every user of a
// Windows computer, in Program Files, with administrator rights and with a
// record of their own. They are for setup programs (app/install/setup), not
// for a program that installs itself: Install refuses to run with
// administrator rights. Find does not see such an install (FindAllUsers
// does), and Install leaves a program that runs from there alone
// (ErrManaged). Experimental: new in 1.3.
//
// On Windows Install first checks the names in Options.Files and refuses
// those Windows would not keep as written: with \ : * ? " < > | or a
// control character, ending in a dot or space, a device name (CON, NUL,
// COM1, ...), longer than 255 characters (1024 bytes for the whole
// path), and two that differ only in case, also from the program's
// <Name>.exe.
//
// On macOS the running .app bundle moves to /Applications/<Name>.app,
// or to ~/Applications/<Name>.app when /Applications is not writable
// (Options.KeepSource copies it instead; Options.Dir is not supported).
// A bundle that macOS runs from a translocated copy (a quarantined app
// opened where it was downloaded) is found where it was opened from. Its
// CFBundleIdentifier must be App.ID. A bundle of the same app at the
// destination goes to the Trash first; one of another app gives
// ErrExists. The quarantine attribute stays: Install does not bypass
// Gatekeeper. Uninstall moves the bundle, and what app/update kept
// beside it, to the Trash, when its identifier is still the record's.
// When registering the file types fails, the app is already in its new
// place and stays there: Find says Partial, and Uninstall or a second
// Install from there work.
//
// The record lists the file types and URL schemes Install registered.
// A reinstall with the same set registers nothing, so the user's own
// choice of default app stays (on Linux it registers again only when
// the menu entry lost the types; Windows always registers again, which
// never changes the user's choice there); when the set changed, Install
// unregisters the old set and registers the new one. sys/assoc
// unregisters all of an app's types at once, so that also drops types
// the program registered itself at run time: register those again
// after Install. One Install or Uninstall runs at a time for the user:
// the others wait for a lock in the records folder, or until their ctx
// ends.
//
// Install never asks for administrator rights and never shows UI: the
// program asks the user. Find, Install, Uninstall and Relaunch refuse to run
// with administrator rights (ErrElevated): an elevated process would
// follow links the user can plant in their own folders. Programs
// installed by Flatpak, Snap or a system package are left alone
// (ErrManaged).
//
// # The record
//
// Install writes a record of every file, link and folder it creates to
// the user's data folder (radlib-install/<ID>.json, outside the install
// folder), before it writes the first file and again after each one, so
// an install that stops part way can still be uninstalled. The record is
// a file the user (and any program the user runs) can change, so
// Uninstall does not trust it: it removes a file only when the file lies
// under one of the folders Install writes to and still has the content
// Install wrote (its SHA-256), a link only when it still points where
// Install pointed it, and a folder only when Install created it and it is
// empty. It never removes a whole tree. Two exceptions: the program in
// the default install folder (named for the app), which app/update
// replaces in place, and a file that an install which stopped part way
// had planned (in the install folder, or named for the app: not the
// command link), are removed whatever their content. Neither holds in a
// folder chosen with Options.Dir, where only the hash counts, so a
// program updated there is left. A reinstall replaces the program file
// at the path Install chose, in either kind of folder: that is what a
// reinstall is for. Desktop files are compared without their
// MimeType lines, which sys/assoc changes in place, and the Windows
// shortcuts, which the shell rewrites on its own, by the program they
// start. Files the program
// creates later in its install folder stay: keep settings and data in
// the folders sys/dirs names, not beside the program. What app/update
// leaves beside the program (the kept previous version, a staged
// update, a program moved aside) goes too in the default folder; in an
// Options.Dir folder it stays and is reported. Files Uninstall
// leaves behind are listed in a *LeftoverError.
//
// These rules limit what a changed record can do, but a program that
// can change the record can also delete the user's files itself. The
// boundary that matters is the one above: elevated code never reads the
// record. On Windows the install folder and shortcuts are named for
// App.Name, which the record also holds, so there a changed record can
// name another program's folder in %LOCALAPPDATA%\Programs; the same
// boundary applies.
//
// # A record that is refused
//
// Find, Install and Uninstall return an error that names the record's
// file when it is damaged, or when it names a folder that these rules do
// not allow, such as the default folder of a home that has since moved.
// They change nothing then, and will not until that file is gone:
//
//  1. Delete the record the error names, radlib-install/<ID>.json in
//     ~/.local/share (Linux), %LOCALAPPDATA% (Windows) or
//     ~/Library/Application Support (macOS).
//  2. Start the installed program itself, from its install folder, and
//     install again: it takes over the copy that is there. A program that
//     fills Options.Files from the folder it runs in is started from its
//     unpacked download instead. Do not delete the install folder. It may
//     hold the only copy of the program (a downloaded AppImage is moved
//     there), and on Linux ~/.local/share/<ID> is also where sys/dirs
//     puts the app's data.
//     A program that a setup program installed (app/install/setup) is
//     installed again with that setup program.
//  3. Without the record Install takes the other files of the old install
//     for the user's own and stops at each with ErrExists: move the file
//     it names to another folder and install again. (A setup program takes
//     over files with the content it would write, so the version that was
//     installed goes in at once.) These are the icons
//     ~/.local/share/icons/hicolor/*/apps/<ID>.png and the command link in
//     ~/.local/bin on Linux, and in the install folder what another
//     version of Options.Files put there and the program, when the
//     download was started.
//
// The program should show the user that error rather than delete the
// record itself: the record is all that says which files are the
// program's.
//
// # Status
//
// Experimental: new in 0.3. Linux is tested in temporary folders only;
// not yet run on a real KDE or GNOME desktop (0.3 smoke list). Windows
// is tested on CI runners in temporary folders and under a test registry
// key. It was tried by hand once on Windows 11 with 0.3: installing
// worked, and uninstalling left the Desktop shortcut and the file type's
// key; both are fixed since and not tried by hand again. macOS is tested
// on CI runners in temporary folders and with a real bundle, without
// translocation. On a real Mac (Apple silicon, macOS 27) the tests in
// temporary folders pass too, with stand-ins for Launch Services and the
// Trash; installing a real bundle was tried there only with an earlier
// build, whose registration failed.
package install
