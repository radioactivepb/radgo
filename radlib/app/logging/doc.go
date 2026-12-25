// Package logging gives log/slog two things it lacks: a log file that
// rotates itself, and a readable, coloured handler for terminals.
//
//	f, err := logging.OpenFile(logging.DefaultPath("myapp"), nil)
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	log := slog.New(slog.NewJSONHandler(f, nil)) // or any handler
//	log.Info("started", "version", version)
//
//	// A command-line tool:
//	slog.SetDefault(slog.New(logging.NewTerminalHandler(os.Stderr, nil)))
//
// It builds on log/slog through its interfaces and does not replace it:
// a File is an io.Writer for any handler (or the log package), and a
// TerminalHandler is a slog.Handler.
//
// # Log files
//
// A File appends to one file and, before a write would take it past
// FileOptions.MaxSize or once it is older than FileOptions.MaxAge, renames
// it to name.1 (shifting name.1 to name.2 and so on, dropping the oldest
// past FileOptions.MaxFiles) and starts a new one. Old files can be
// gzipped (name.1.gz). DefaultPath puts the file in the application's log
// folder from sys/dirs (~/.local/state/myapp on Linux, ~/Library/Logs/myapp
// on macOS, %LocalAppData%\myapp on Windows).
//
// Crashes: every Write goes to the file at once, unbuffered, with one
// write call in append mode, so whatever was written is in the file after
// any crash of the program (Sync is needed only against a crash of the
// machine). Rotation renames whole files, so a crash during it leaves
// every record in one of the files; at worst an old file is left
// uncompressed, or a partial name.1.gz.tmp is left beside it.
//
// Concurrent writers: a File is safe for concurrent use. Several processes
// may also open the same path: appends do not overwrite each other, each
// Write checks that its file is still the one at the path and follows a
// rotation made by another process, and rotations take an exclusive
// sys/flock lock on name.lock, a small file kept beside the log (its
// modification time is when the current file was started, which MaxAge
// is measured from). That check costs one stat call per Write. Plain
// writes are not under that lock, so there is a short window: a record
// another process writes just as the file is rotated can land in the
// file being rotated out. With MaxFiles negative that file is deleted,
// and with Compress it is compressed, so such a record is lost; with
// plain old files it is in name.1.
//
// A rotation moves the file to name.rotating before shifting the old
// files, so a rename that fails (on Windows, while another process has
// the log open) leaves the old files as they were; a name.rotating left
// by a crash is shifted in at the next rotation.
//
// # Terminal handler
//
// A TerminalHandler writes one line per record for people to read:
//
//	15:04:05.000 INFO  server started addr=:8080 tls=true
//	15:04:06.123 WARN  slow request path=/api/items took=1.2s
//
// with the level coloured when the output takes colour. With the default
// ColorAuto that is decided by sys/term: only when the writer is an
// *os.File that is a terminal, and never when NO_COLOR is set
// (term.DetectColor gives the details, FORCE_COLOR included). Control
// characters in messages, keys and values are written escaped, so a logged
// string cannot move the cursor, change colours or retitle the terminal.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// The File is tested on Linux, including
// rotation by another File on the same path and concurrent writers in
// one process. The Windows tests run only on the GitHub CI; the macOS
// tests run there and have passed on a real Mac (Apple silicon, macOS
// 27). On Windows the log is opened with delete sharing, so a File can
// rotate it while another File (in this or another process) has it open.
// A program that opens the log without delete sharing, as many editors
// do, still makes rotation fail while it has it open (the error is
// returned and writing carries on in the same file). The terminal
// handler's output format is this package's own; colour detection is that
// of sys/term.
package logging
