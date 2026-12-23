//go:build unix

package service

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestRunSignals(t *testing.T) {
	r := &recorder{}
	n := &Notifier{b: r, managed: true}
	reloads := make(chan struct{}, 4)
	o := &RunOptions{StopTimeout: 3 * time.Second, OnReload: func() { reloads <- struct{}{} }}
	err := runSignals(func(ctx context.Context, n *Notifier) error {
		syscall.Kill(syscall.Getpid(), syscall.SIGHUP)
		select {
		case <-reloads:
		case <-time.After(10 * time.Second):
			t.Error("no reload after SIGHUP")
		}
		for i := 0; i < 1000 && r.list() != "ready,reloading,ready"; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Error("ctx not cancelled after SIGTERM")
		}
		return ctx.Err() // a clean stop: Run returns nil
	}, o, n, []os.Signal{syscall.SIGTERM, syscall.SIGINT}, syscall.SIGHUP)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.list(); got != "ready,reloading,ready,stopping,extend 3s" {
		t.Fatalf("calls = %s", got)
	}
}
