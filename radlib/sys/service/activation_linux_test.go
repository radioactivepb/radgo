package service

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func testChild(mode string) int {
	switch mode {
	case "service":
		return e2eService()
	case "activation":
		// systemd sets LISTEN_PID to the service's own PID before exec;
		// the test parent cannot know it, so the child does that part.
		os.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid()))
		socks, err := InheritedSockets()
		if err != nil {
			fmt.Println("error", err)
			return 1
		}
		for _, k := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
			if _, ok := os.LookupEnv(k); ok {
				fmt.Println("error", k, "still set")
			}
		}
		for _, s := range socks {
			if s.Name == "dgram" {
				pc, err := s.PacketConn()
				if err != nil {
					fmt.Println("error", err)
					return 1
				}
				fmt.Println(s.Name, pc.LocalAddr())
				continue
			}
			l, err := s.Listener()
			if err != nil {
				fmt.Println("error", err)
				return 1
			}
			fmt.Println(s.Name, l.Addr())
		}
		if again, _ := InheritedSockets(); again != nil {
			fmt.Println("error second call returned sockets")
		}
		fmt.Println("done")
		return 0
	}
	fmt.Fprintln(os.Stderr, "unknown child mode", mode)
	return 2
}

func TestInheritedSockets(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no local network:", err)
	}
	defer l.Close()
	lf, err := l.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	pf, err := pc.(*net.UDPConn).File()
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), "SERVICE_TEST_CHILD=activation", "LISTEN_FDS=3", "LISTEN_FDNAMES=web::dgram")
	cmd.ExtraFiles = []*os.File{lf, lf, pf}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	want := []string{
		"web " + l.Addr().String(),
		"unknown " + l.Addr().String(),
		"dgram " + pc.LocalAddr().String(),
		"done",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("child printed\n%s\nwant\n%s", out, strings.Join(want, "\n"))
	}
}

func TestSocketsFrom(t *testing.T) {
	for _, tt := range []struct{ pid, fds string }{
		{"", "1"}, {"8", "1"}, {"7", ""}, {"7", "0"},
	} {
		s, err := socketsFrom(tt.pid, tt.fds, "", 7)
		if s != nil || err != nil {
			t.Errorf("socketsFrom(%q, %q) = %v, %v", tt.pid, tt.fds, s, err)
		}
	}
	for _, fds := range []string{"-1", "x", "100000"} {
		if _, err := socketsFrom("7", fds, "", 7); err == nil {
			t.Errorf("socketsFrom(LISTEN_FDS=%q) = nil error", fds)
		}
	}
	if _, err := (Socket{}).Listener(); err == nil {
		t.Error("Listener without File = nil error")
	}
}
