// Command qasvc is the sys/service helper of the 0.3 smoke kit (radgo
// #14; the steps are in smoke-items-14.md). It installs itself as a
// service and is also the service body.
//
//	qasvc install [-system] [-manual] [-restart on-failure|always|never]
//	              [-listen NET:ADDR] [-exec PATH]
//	qasvc uninstall [-system]
//	qasvc start [-system]
//	qasvc stop [-system]
//	qasvc query [-system]
//	qasvc reload [-system]  ask the running service to reload: it logs "qasvc reload"
//	qasvc crash [-system]   kill the running service, so the manager restarts it
//	qasvc run               the service body: a log line every 10 s with a
//	                        tick attribute; answers "hello from qasvc" on a
//	                        Listen socket
//
// The service is named org.radgo.qasvc.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/service"
)

const name = "org.radgo.qasvc"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	system := fs.Bool("system", false, "System scope (needs root or an administrator)")
	manual := fs.Bool("manual", false, "start only on request (or on a connection with -listen)")
	restart := fs.String("restart", "on-failure", "on-failure, always or never")
	listen := fs.String("listen", "", "a socket for systemd to open, as NET:ADDR (tcp:127.0.0.1:47811)")
	exe := fs.String("exec", "", "the program to install (default: this one)")
	fs.Parse(args)
	scope := service.User
	if *system {
		scope = service.System
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var err error
	switch cmd {
	case "install":
		c := service.Config{
			Name:        name,
			DisplayName: "radgo qasvc",
			Description: "radgo sys/service smoke test helper",
			Args:        []string{"run"},
			Scope:       scope,
			Notify:      true,
			Reload:      true,
		}
		if *exe != "" {
			c.Exec = []string{*exe}
		}
		if *manual {
			c.Start = service.StartManual
		}
		switch *restart {
		case "always":
			c.Restart = service.RestartAlways
		case "never":
			c.Restart = service.RestartNever
		}
		if *listen != "" {
			n, a, ok := strings.Cut(*listen, ":")
			if !ok {
				fail(errors.New("-listen wants NET:ADDR"))
			}
			c.Listen = []service.Listen{{Network: n, Address: a}}
		}
		err = service.Install(ctx, c)
	case "uninstall":
		err = service.Uninstall(ctx, scope, name)
	case "start":
		err = service.Start(ctx, scope, name)
	case "stop":
		err = service.Stop(ctx, scope, name)
	case "reload":
		err = service.Reload(ctx, scope, name)
	case "query":
		var info service.Info
		info, err = service.Query(ctx, scope, name)
		if err == nil {
			fmt.Printf("state=%s pid=%d autostart=%v", info.State, info.PID, info.AutoStart)
			if info.ExitKnown {
				fmt.Printf(" exit=%d", info.ExitCode)
			}
			fmt.Println()
		}
	case "crash":
		var info service.Info
		info, err = service.Query(ctx, scope, name)
		if err == nil {
			if info.PID == 0 {
				err = fmt.Errorf("not running (%s)", info.State)
				break
			}
			var p *os.Process
			if p, err = os.FindProcess(info.PID); err == nil {
				err = p.Kill()
				fmt.Println("killed", info.PID)
			}
		}
	case "run":
		err = run()
	default:
		usage()
	}
	if err != nil {
		fail(err)
	}
}

func run() error {
	return service.Run(func(ctx context.Context, n *service.Notifier) error {
		log := slog.New(service.NewLogHandler(name, nil))
		socks, err := service.InheritedSockets()
		if err != nil {
			return err
		}
		for _, s := range socks {
			l, err := s.Listener()
			if err != nil {
				return err
			}
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					io.WriteString(c, "hello from qasvc\n")
					c.Close()
				}
			}()
		}
		log.Info("qasvc started", "managed", n.Managed(), "sockets", len(socks), "pid", os.Getpid())
		n.Status("ticking")
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for tick := 1; ; tick++ {
			log.Info("qasvc tick", "tick", tick)
			select {
			case <-ctx.Done():
				log.Info("qasvc stopping")
				return nil
			case <-t.C:
			}
		}
	}, &service.RunOptions{OnReload: func() {
		slog.New(service.NewLogHandler(name, nil)).Info("qasvc reload")
	}})
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: qasvc install|uninstall|start|stop|reload|query|crash|run [-system] ...")
	os.Exit(2)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "qasvc:", err)
	if errors.Is(err, service.ErrUnsupported) && strings.Contains(err.Error(), "autostart") {
		fmt.Fprintln(os.Stderr, "qasvc: on Windows, per-user background programs use sys/autostart")
	}
	os.Exit(1)
}
