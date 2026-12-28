// Package nowplaying shows what a media program plays in the system's
// media controls and receives their commands. The controls are the
// Windows media flyout and lock screen, Now Playing in macOS's Control
// Center, and the media controls of GNOME Shell and KDE Plasma. Their
// commands include the keyboard's media keys and headset buttons.
//
// Use it in a music, podcast or video player that should answer the
// media keys on every desktop with one piece of code. Use sys/mpris
// instead for MPRIS features this package leaves out (volume, OpenUri,
// Quit, extra metadata keys), on Linux only.
//
// One Session per process reports the current track (title, artists,
// album, length, cover), whether it plays, the position, shuffle and
// repeat. The system's commands arrive through the On… callbacks in
// Options:
//
//	s, err := nowplaying.New(ctx, &nowplaying.Options{
//		Name:          "example",
//		Identity:      "Example Player",
//		OnPlay:        play,
//		OnPause:       pause,
//		OnNext:        next,
//		OnPrevious:    previous,
//		OnSetPosition: seekTo,
//	})
//	if err != nil { ... }
//	defer s.Close()
//	s.SetMetadata(nowplaying.Metadata{
//		Title: "Song", Artists: []string{"Band"},
//		Length: 3*time.Minute + 20*time.Second,
//	})
//	s.SetStatus(nowplaying.Playing)
//
// A command is offered only when its callback is set: the system greys
// out or hides the others. SetCanGoNext and the other SetCan… methods
// turn a command off and on while the program runs, for example at the
// end of a queue.
//
// # Callbacks
//
// Every callback runs on one goroutine of the Session, one at a time and
// in the order the commands came, whatever thread the system used. A
// callback should return quickly, for example by posting the work to the
// program's own loop. It may call the Session's methods, Close included.
// At most 32 commands wait at a time; more are dropped, so a flood of
// requests cannot grow memory.
//
// # Platforms
//
//   - Linux and the BSDs: MPRIS 2.2 on the D-Bus session bus, through
//     sys/mpris. The bus name is org.mpris.MediaPlayer2.<Name>; when a
//     second copy of the program runs, it gets the ".instance<pid>"
//     suffix that MPRIS allows.
//   - Windows 10 and later: SystemMediaTransportControls, through WinRT.
//     See "The program's name on Windows" below.
//   - macOS 10.13.2 and later: MPNowPlayingInfoCenter and
//     MPRemoteCommandCenter in the MediaPlayer framework. Commands arrive
//     through the main thread's run loop, so the program must run one
//     (any AppKit program does, radui's window package included). A
//     command-line program without one shows its track but gets no
//     commands.
//
// Other systems return ErrUnavailable from New.
//
// # The program's name on Windows
//
// The media controls name a session by an AppUserModelID. They show the
// name and icon of the Start Menu shortcut that carries that ID, and
// "Unknown app" when there is none, as for a program that was only
// downloaded and started. Options.Identity plays no part.
//
// Set Options.DesktopEntry to the program's ID and install the program
// with such a shortcut: app/install writes one with App.ID, so use the
// same value (sys/notify takes it too), and any other installer that
// sets the shortcut's AppUserModelID will do. The Session puts the ID on
// its hidden window and leaves the process's ID, and so the program's
// taskbar buttons, as they are. With Options.Window it sets nothing; a
// program that wants the DesktopEntry name leaves Window zero, and then
// a click on the media flyout does not bring its window forward.
//
// # Cover art
//
// Metadata.ArtURL names a cover image by file:// or https:// URL.
// Metadata.Art holds the encoded image itself (PNG, JPEG, GIF, WebP or
// BMP), as media/tags reads it from a file; it wins over ArtURL. On
// Linux the Session writes Art to a file of its own, mode 0600, under
// $XDG_RUNTIME_DIR (in a Flatpak, the folder of that directory that the
// host can see), or else the user cache folder; it removes the file when
// the track changes and on Close.
//
// On Windows and macOS the Session reads a file:// cover itself, at most
// DefaultMaxArtBytes, again for every track (a program may write each
// cover to the same file). Windows takes only paths with a drive letter,
// never a network (UNC) path, which would send the user's credentials
// to that server. Windows fetches an http(s) cover itself; on macOS the
// Session downloads it (at most DefaultMaxArtBytes, 15 seconds, with
// Options.ArtHeader) and
// shows the track again when it arrives.
//
// # Status
//
// Experimental: the Linux backend is tested against an MPRIS client on a
// private D-Bus daemon, not yet against GNOME Shell or KDE Plasma
// themselves. The Windows and macOS backends were tried by hand (0.3, on
// Windows 11 and macOS): the track showed and the media keys arrived.
// Windows called the app "Unknown app"; the change to
// Options.DesktopEntry made for that has not been seen on a real machine.
package nowplaying
