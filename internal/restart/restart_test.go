//go:build unix

package restart

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const variable = "RADGO_RESTART_TEST"

func TestMain(m *testing.M) {
	switch os.Getenv(variable) {
	case "first": // with a child, becomes the second
		if err := sleep(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Setenv(variable, "second")
		fmt.Println(Run(func() error { return syscall.Exec(os.Args[0], os.Args, os.Environ()) }))
		os.Exit(1)
	case "second":
		time.Sleep(50 * time.Millisecond)
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		fmt.Println("child:", pid, err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// sleep starts a process that would go on.
func sleep() error {
	c := exec.Command("sleep", "60")
	done := make(chan struct{})
	return Start(func() error {
		if err := c.Start(); err != nil {
			return err
		}
		go func() { c.Wait(); close(done) }()
		return nil
	}, func() { c.Process.Kill() }, done)
}

func TestNoChildLeft(t *testing.T) {
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), variable+"=first")
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "child: -1 "+syscall.ECHILD.Error()) {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestExecFails(t *testing.T) {
	no := errors.New("no")
	if err := Start(func() error { return no }, nil, nil); err != no || len(children) != 0 {
		t.Fatalf("%v, %d children", err, len(children))
	}
	for range 3 {
		if err := sleep(); err != nil {
			t.Fatal(err)
		}
		if err := Run(func() error { return no }); err != no {
			t.Fatal(err)
		}
	}
	if len(children) != 1 || !children[0].ended() {
		t.Errorf("%d children", len(children))
	}
}

// One that doesn't end holds up nothing for long.
func TestChildStays(t *testing.T) {
	if testing.Short() {
		t.Skip("takes 2 s")
	}
	done := make(chan struct{})
	defer close(done)
	for range 2 {
		Start(func() error { return nil }, func() {}, done)
	}
	ran := false
	begin := time.Now()
	Run(func() error { ran = true; return nil })
	if d := time.Since(begin); !ran || d > limit+time.Second {
		t.Errorf("ran %v after %v", ran, d)
	}
}
