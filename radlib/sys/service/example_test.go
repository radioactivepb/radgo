package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"

	"git.radon.win/radon/radgo/radlib/sys/service"
)

// A service body: Run cancels ctx when the manager asks the service to
// stop (or on Ctrl+C when started by hand), and reports ready once the
// work can start.
func Example_run() {
	err := service.Run(func(ctx context.Context, n *service.Notifier) error {
		slog.SetDefault(slog.New(service.NewLogHandler("org.example.SyncD", nil)))
		slog.Info("syncing", "folders", 3)
		n.Status("syncing 3 folders")
		<-ctx.Done() // the real work goes here
		return nil
	}, &service.RunOptions{OnReload: func() { slog.Info("reloading settings") }})
	if err != nil {
		os.Exit(1) // so the manager sees a failure
	}
}

// Installing the program itself as a user service and starting it. A
// System service needs root or an administrator: run this from a helper
// started with those rights, and give it a program in a folder only they
// can change.
func Example_install() {
	ctx := context.Background()
	err := service.Install(ctx, service.Config{
		Name:        "org.example.SyncD",
		Description: "Keeps Example folders in sync",
		Args:        []string{"--service"},
		Notify:      true, // the program calls service.Run
		Reload:      true, // with RunOptions.OnReload set
	})
	switch {
	case errors.Is(err, service.ErrUnsupported):
		log.Print("no background services here; falling back to sys/autostart")
		return
	case errors.Is(err, service.ErrExists):
		log.Print("another program uses that name")
		return
	case err != nil:
		log.Fatal(err)
	}
	if err := service.Start(ctx, service.User, "org.example.SyncD"); err != nil {
		log.Fatal(err)
	}
	info, err := service.Query(ctx, service.User, "org.example.SyncD")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info.State, info.PID)
}

// After changing a settings file that the service reads: ask it to read
// the file again, if it is running.
func ExampleReload() {
	err := service.Reload(context.Background(), service.User, "org.example.SyncD")
	switch {
	case errors.Is(err, service.ErrNotRunning), errors.Is(err, service.ErrNotInstalled):
		// It will read the new settings when it starts.
	case err != nil:
		log.Print(err)
	}
}

// Socket activation on systemd: Install with Listen writes a .socket
// unit; systemd starts the service on the first connection and passes the
// socket, which InheritedSockets returns.
func Example_socketActivation() {
	// When installing:
	_ = service.Config{
		Name:   "org.example.Echo",
		Start:  service.StartManual,
		Listen: []service.Listen{{Network: "tcp", Address: "127.0.0.1:47811"}},
	}
	// In the service:
	socks, err := service.InheritedSockets()
	if err != nil {
		log.Fatal(err)
	}
	for _, s := range socks {
		l, err := s.Listener()
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				io.Copy(c, c)
				c.Close()
			}
		}()
	}
}

// Logging to journald or the Windows Event Log under a service manager,
// and to stderr otherwise. Attributes become journald fields (MYAPP_USER
// below).
func ExampleNewLogHandler() {
	h := service.NewLogHandler("org.example.SyncD", &service.LogOptions{Level: slog.LevelDebug})
	logger := slog.New(h).WithGroup("myapp")
	logger.Info("signed in", "user", "ada")
}
