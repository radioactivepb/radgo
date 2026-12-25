//go:build linux || darwin || windows

package proc

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// kill ends a helper that StartDetached left running.
func kill(t *testing.T, c *exec.Cmd) {
	t.Cleanup(func() {
		if c.Process != nil {
			c.Process.Kill()
		}
	})
}

func TestStartDetachedRunning(t *testing.T) {
	c := procHelperCmd("sleep")
	kill(t, c)
	if err := StartDetached(context.Background(), c, &DetachOptions{Wait: 300 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	p, err := Find(c.Process.Pid)
	if err != nil || p.Zombie {
		t.Fatalf("the program is not running: %+v, %v", p, err)
	}
}

// The program goes on after the one that started it has ended.
func TestStartDetachedOutlives(t *testing.T) {
	launcher := procHelperCmd("launch")
	out, err := launcher.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("the launcher said %q", out)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
	})
	time.Sleep(500 * time.Millisecond)
	if p, err := Find(pid); err != nil || p.Zombie {
		t.Errorf("the program ended with its launcher: %+v, %v", p, err)
	}
}

func TestStartDetachedExits(t *testing.T) {
	// An unknown mode makes the helper exit with status 2.
	c := procHelperCmd("fail")
	start := time.Now()
	err := StartDetached(context.Background(), c, &DetachOptions{Wait: 30 * time.Second})
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("failing program: %v, want exit status 2", err)
	}
	c = procHelperCmd("succeed")
	if err := StartDetached(context.Background(), c, &DetachOptions{Wait: 30 * time.Second}); err != nil {
		t.Errorf("program that ends with 0: %v", err)
	}
	if d := time.Since(start); d > 25*time.Second {
		t.Errorf("waited %v for programs that had ended", d)
	}
}

func TestStartDetachedFailureKept(t *testing.T) {
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	c := procHelperCmd("complain")
	c.Stderr = log
	if err := StartDetached(context.Background(), c, &DetachOptions{Wait: 30 * time.Second}); err == nil {
		t.Fatal("no error")
	}
	if b, _ := os.ReadFile(log.Name()); !bytes.Contains(b, []byte("cannot do that")) {
		t.Errorf("stderr file holds %q", b)
	}
}

func TestStartDetachedContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c := procHelperCmd("sleep")
	kill(t, c)
	if err := StartDetached(ctx, c, &DetachOptions{Wait: 30 * time.Second}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	if p, err := Find(c.Process.Pid); err != nil || p.Zombie {
		t.Errorf("cancelling ended the program: %+v, %v", p, err)
	}
	cancel()
	c = procHelperCmd("sleep")
	kill(t, c)
	if err := StartDetached(ctx, c, &DetachOptions{NoWait: true}); err == nil || c.Process != nil {
		t.Errorf("started with a context that had ended: %v", err)
	}
}

func TestStartDetachedRefuses(t *testing.T) {
	ctx := context.Background()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	piped := procHelperCmd("sleep")
	piped.Stdout = new(bytes.Buffer)
	for name, c := range map[string]*exec.Cmd{
		"context": exec.CommandContext(ctx, exe, "-test.run=^$"),
		"pipe":    piped,
	} {
		kill(t, c)
		if err := StartDetached(ctx, c, &DetachOptions{Wait: time.Second}); err == nil || c.Process != nil {
			t.Errorf("%s: started, %v", name, err)
		}
	}
	// With an extension: without one, Windows says exec.ErrNotFound.
	missing := exec.Command(filepath.Join(t.TempDir(), "missing.exe"))
	if err := StartDetached(ctx, missing, &DetachOptions{Wait: time.Second}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing program: %v", err)
	}
}

func TestStartDetachedOptions(t *testing.T) {
	ctx := context.Background()
	// No options: watched for the default time, then left running.
	c := procHelperCmd("sleep")
	kill(t, c)
	start := time.Now()
	if err := StartDetached(ctx, c, nil); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < DefaultDetachWait {
		t.Errorf("watched for %v, want %v", d, DefaultDetachWait)
	}
	// NoWait does not watch, whatever Wait says.
	c = procHelperCmd("fail")
	start = time.Now()
	if err := StartDetached(ctx, c, &DetachOptions{NoWait: true, Wait: time.Hour}); err != nil {
		t.Errorf("not watched: %v", err)
	}
	if d := time.Since(start); d > 25*time.Second {
		t.Errorf("waited %v", d)
	}
	c = procHelperCmd("sleep")
	kill(t, c)
	if err := StartDetached(ctx, c, &DetachOptions{Wait: -time.Second}); err == nil || c.Process != nil {
		t.Errorf("a negative wait: started, %v", err)
	}
}
