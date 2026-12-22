package service

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// e2eService is the service body the end-to-end tests install: it logs a
// line with a tick attribute and one for each reload, and answers on any
// socket it inherits.
func e2eService() int {
	reload := func() { slog.New(NewLogHandler("org.radgo.e2e", nil)).Info("e2e reloaded") }
	err := Run(func(ctx context.Context, n *Notifier) error {
		log := slog.New(NewLogHandler("org.radgo.e2e", nil))
		log.Info("e2e started", "tick", 1, "managed", n.Managed())
		socks, err := InheritedSockets()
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
					io.WriteString(c, "hello from e2e\n")
					c.Close()
				}
			}()
		}
		<-ctx.Done()
		log.Info("e2e stopping")
		return nil
	}, &RunOptions{OnReload: reload})
	if err != nil {
		return 1
	}
	return 0
}

func waitState(t *testing.T, scope Scope, name string, want State) Info {
	t.Helper()
	var info Info
	var err error
	for i := 0; i < 100; i++ {
		info, err = Query(context.Background(), scope, name)
		if err == nil && info.State == want {
			return info
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Query = %+v, %v; want %v", info, err, want)
	return info
}

// waitLog waits until read's result holds want.
func waitLog(t *testing.T, what, want string, read func() string) {
	t.Helper()
	var got string
	for i := 0; i < 100; i++ {
		if got = read(); strings.Contains(got, want) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("%s has no %q:\n%s", what, want, got)
}

// checkReload reloads the running service and checks that the same process
// logged it, through read.
func checkReload(t *testing.T, scope Scope, name, what string, read func() string) {
	t.Helper()
	pid := waitState(t, scope, name, Running).PID
	if err := Reload(context.Background(), scope, name); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	waitLog(t, what, "e2e reloaded", read)
	if info := waitState(t, scope, name, Running); info.PID != pid {
		t.Errorf("PID %d after a reload, was %d", info.PID, pid)
	}
}
