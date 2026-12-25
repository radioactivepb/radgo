package zzwincheck

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// childEnv names the one test that this process is to run itself.
const childEnv = "ZZWINCHECK_CHILD"

// isolated runs body in a new process of the test binary and relays its
// -v output. The process and everything it started are killed after
// limit. Its temporary folder is one made here and removed afterwards, so
// nothing is left behind even when it was killed.
func isolated(t *testing.T, limit time.Duration, body func(t *testing.T)) {
	t.Helper()
	if os.Getenv(childEnv) == t.Name() {
		body(t)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := os.MkdirTemp("", "zzwincheck-")
	if err != nil {
		t.Fatal(errText(err))
	}
	defer func() {
		var err error
		for range 20 { // a process just killed can hold a file a moment
			if err = os.RemoveAll(tmp); err == nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Log("temporary folder not removed:", redact(err.Error()))
	}()

	cmd := exec.Command(exe, "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1",
		"-test.timeout="+(limit+time.Minute).String())
	cmd.Env = append(os.Environ(), childEnv+"="+t.Name(), "TMP="+tmp, "TEMP="+tmp)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	cmd.WaitDelay = 5 * time.Second

	var skipped, passed bool
	relayed := make(chan struct{})
	go func() {
		defer close(relayed)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "--- SKIP: "):
				skipped = true
			case strings.HasPrefix(line, "--- PASS: "):
				passed = true
			case strings.HasPrefix(line, "--- FAIL: "), strings.HasPrefix(line, "=== "), line == "PASS", line == "FAIL":
			default:
				fmt.Println(redact(line))
			}
		}
		io.Copy(io.Discard, pr) // after a line too long for the scanner
	}()

	start := time.Now()
	if err := cmd.Start(); err != nil {
		pw.Close()
		t.Fatal(errText(err))
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timedOut := false
	select {
	case err = <-done:
	case <-time.After(limit):
		timedOut = true
		// The whole tree: shells and conhost are children of the child.
		exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		cmd.Process.Kill()
		err = <-done
	}
	pw.Close()
	<-relayed
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it passed, but something still held its output
	}
	switch {
	case timedOut:
		t.Fatalf("HUNG: still running after %v, killed; the last lines above show where", limit)
	case err != nil:
		t.Fatalf("failed after %v: %s", time.Since(start).Round(time.Millisecond), errText(err))
	case skipped:
		t.Skip("skipped (reason above)")
	case !passed:
		t.Fatal("the test process ended without a result")
	}
}

// needDesktop skips a test that opens windows unless RADUI_E2E is set, as
// radui's own end-to-end tests do.
func needDesktop(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to run the tests that open windows")
	}
}

var usersPath = regexp.MustCompile(`(?i)([A-Z]:\\+Users\\+)[^\\/"'>:\r\n]+`)

// redact removes user and machine names from a line of the report.
func redact(s string) string {
	s = usersPath.ReplaceAllString(s, "${1}<user>")
	for _, v := range []struct{ env, as string }{
		{"USERPROFILE", "<profile>"}, {"COMPUTERNAME", "<machine>"},
		{"USERDOMAIN", "<domain>"}, {"USERNAME", "<user>"},
	} {
		if val := os.Getenv(v.env); len(val) >= 3 {
			s = regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(val)+`\b`).ReplaceAllString(s, v.as)
		}
	}
	return s
}

// errText is err's text for the report.
func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return redact(err.Error())
}

// within runs f on a goroutine of its own and fails the test if it has
// not returned after d. f must not call t.Fatal or t.Skip.
func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("HUNG: %s did not return within %v", what, d)
	}
}
