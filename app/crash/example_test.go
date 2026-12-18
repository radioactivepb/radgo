package crash_test

import (
	"fmt"
	"log/slog"
	"os"

	"git.radon.win/radon/radlib-go/v2/app/crash"
)

// Start crash capture at the top of main, then offer earlier crash
// reports to the user. Real programs leave Options.Dir empty to use the
// state folder.
func Example() {
	dir, _ := os.MkdirTemp("", "crash-example-")
	defer os.RemoveAll(dir)

	rec, err := crash.Init("myapp", &crash.Options{Dir: dir, Version: "1.4.0"})
	if err != nil {
		fmt.Println(err) // carry on without crash reports
		return
	}
	defer rec.Close() // a clean exit leaves nothing behind

	reports, err := rec.Pending()
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, r := range reports {
		// Show r.String() in a dialog; send or save it if the user
		// agrees; then forget it.
		fmt.Println(r.String())
		r.Delete()
	}
	fmt.Println(len(reports), "earlier crashes")
	// Output: 0 earlier crashes
}

// Keep the last log records for a crash report while logging to standard
// output as before.
func ExampleRecorder_Handler() {
	dir, _ := os.MkdirTemp("", "crash-example-")
	defer os.RemoveAll(dir)
	rec, err := crash.Init("", &crash.Options{Dir: dir, LogLines: 50})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer rec.Close()

	console := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelWarn,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{} // keep the example's output fixed
			}
			return a
		},
	})
	log := slog.New(rec.Handler(console))
	log.Info("opened", "file", "notes.txt") // kept for a report only
	log.Warn("disk almost full", "free_MiB", 12)
	// Output: level=WARN msg="disk almost full" free_MiB=12
}

// Run background work so that a panic in it records the full panic value
// before the program crashes.
func ExampleGo() {
	crash.Go(func() {
		// ... work that might panic ...
	})
}

// Save a report where the user chooses, for attaching to an email.
func ExampleReport_WriteTo() {
	save := func(r *crash.Report, path string) error {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		if _, err := r.WriteTo(f); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	_ = save
}
