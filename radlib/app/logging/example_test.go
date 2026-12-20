package logging_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/app/logging"
)

// Log JSON to a file that rotates at 1 MiB and keeps three gzipped old
// files. Real programs pass logging.DefaultPath("myapp").
func ExampleOpenFile() {
	dir, _ := os.MkdirTemp("", "logging-example-")
	defer os.RemoveAll(dir)

	f, err := logging.OpenFile(filepath.Join(dir, "myapp.log"), &logging.FileOptions{
		MaxSize:  1 << 20,
		MaxFiles: 3,
		Compress: true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()

	log := slog.New(slog.NewJSONHandler(f, nil))
	log.Info("started", "version", "1.4.0")

	b, _ := os.ReadFile(filepath.Join(dir, "myapp.log"))
	fmt.Println(len(b) > 0)
	// Output: true
}

// A command-line tool logs readable lines to standard error, coloured
// when that is a terminal and NO_COLOR is not set.
func ExampleNewTerminalHandler() {
	h := logging.NewTerminalHandler(os.Stdout, &logging.TerminalOptions{
		Level:    slog.LevelDebug,
		Color:    logging.ColorNever, // os.Stderr and ColorAuto in a real tool
		OmitTime: true,
	})
	log := slog.New(h)
	log.Debug("reading config", "path", "/etc/myapp.toml")
	log.Info("server started", "addr", ":8080", "tls", true)
	log.With("req", 42).Warn("slow request", "took", "1.2 s")
	// Output:
	// DEBUG reading config path=/etc/myapp.toml
	// INFO  server started addr=:8080 tls=true
	// WARN  slow request req=42 took="1.2 s"
}
