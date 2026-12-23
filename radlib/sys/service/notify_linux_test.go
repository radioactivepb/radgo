package service

import (
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// listenGram opens a unixgram socket at addr for a test.
func listenGram(t *testing.T, addr string) *net.UnixConn {
	t.Helper()
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func readGram(t *testing.T, c *net.UnixConn) string {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	b := make([]byte, 4096)
	n, err := c.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(b[:n])
}

func TestNotifySocket(t *testing.T) {
	for _, addr := range []string{
		filepath.Join(t.TempDir(), "notify"),
		"@radgo-service-test-" + strconv.Itoa(int(time.Now().UnixNano())),
	} {
		t.Run(addr[:1], func(t *testing.T) {
			c := listenGram(t, addr)
			n := notifierFrom(addr, "", "", 1, false)
			if !n.Managed() {
				t.Fatal("not managed with NOTIFY_SOCKET")
			}
			check := func(err error, want string) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				if got := readGram(t, c); got != want {
					t.Fatalf("sent %q, want %q", got, want)
				}
			}
			check(n.Ready(), "READY=1")
			check(n.Status("a\nREADY=1"), "STATUS=a READY=1")
			check(n.Watchdog(), "WATCHDOG=1")
			check(n.ExtendTimeout(1500*time.Millisecond), "EXTEND_TIMEOUT_USEC=1500000")
			check(n.b.stopping(), "STOPPING=1")
			if err := n.b.reloading(); err != nil {
				t.Fatal(err)
			}
			got := readGram(t, c)
			if !strings.HasPrefix(got, "RELOADING=1\nMONOTONIC_USEC=") {
				t.Fatalf("reloading sent %q", got)
			}
			us, err := strconv.ParseInt(strings.TrimPrefix(got, "RELOADING=1\nMONOTONIC_USEC="), 10, 64)
			if err != nil || us <= 0 {
				t.Fatalf("MONOTONIC_USEC in %q", got)
			}
		})
	}
}

func TestNotifierFrom(t *testing.T) {
	tests := []struct {
		sock, usec, pid string
		managed         bool
		wd              time.Duration
	}{
		{"", "", "", false, 0},
		{"relative", "", "", false, 0},
		{"@", "", "", false, 0},
		{"vsock:2:9", "", "", false, 0},
		{"", "30000000", "", false, 30 * time.Second},
		{"", "30000000", "7", false, 30 * time.Second},
		{"", "30000000", "8", false, 0},
		{"", "0", "", false, 0},
		{"", "-5", "", false, 0},
		{"", "x", "", false, 0},
		{"", "99999999999999999999", "", false, 0},
		{"/run/n", "", "", true, 0},
	}
	for _, tt := range tests {
		n := notifierFrom(tt.sock, tt.usec, tt.pid, 7, false)
		if n.Managed() != tt.managed || n.WatchdogInterval() != tt.wd {
			t.Errorf("notifierFrom(%q, %q, %q) = managed %v, wd %v", tt.sock, tt.usec, tt.pid, n.Managed(), n.WatchdogInterval())
		}
	}
	if !notifierFrom("", "", "", 7, true).Managed() {
		t.Error("managed flag lost")
	}
}

func TestNotifyNoListener(t *testing.T) {
	n := notifierFrom(filepath.Join(t.TempDir(), "gone"), "", "", 1, false)
	if err := n.Ready(); err == nil {
		t.Error("Ready to a missing socket = nil")
	}
}
