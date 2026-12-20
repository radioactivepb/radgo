package ice

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// pionPeer runs the Pion ICE agent from internal/interop/pion.
func pionPeer(t *testing.T, args ...string) (io.WriteCloser, *bufio.Scanner) {
	bin := os.Getenv("RADLIB_PION")
	if bin == "" {
		t.Skip("RADLIB_PION not set (build internal/interop/pion)")
	}
	cmd := exec.Command(bin, append([]string{"ice"}, args...)...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	return in, bufio.NewScanner(out)
}

func testPion(t *testing.T, weControl bool) {
	var args []string
	if !weControl {
		args = append(args, "-controlling")
	}
	in, sc := pionPeer(t, args...)
	a, err := NewAgent(loopCfg())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var mu sync.Mutex
	send := func(s string) {
		mu.Lock()
		fmt.Fprintln(in, s)
		mu.Unlock()
	}
	u, p := a.LocalCredentials()
	send("CRED " + u + " " + p)
	a.OnCandidate(func(c *Candidate) {
		if c == nil {
			send("END")
			return
		}
		send("CAND " + c.String())
	})
	a.Gather()
	connected := make(chan bool, 1)
	go func() {
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "CRED "):
				f := strings.Fields(line)
				a.SetRemoteCredentials(f[1], f[2])
			case strings.HasPrefix(line, "CAND "):
				c, err := ParseCandidate(line[5:])
				if err != nil {
					t.Errorf("pion candidate %q: %v", line, err)
					continue
				}
				a.AddRemoteCandidate(c)
			case line == "CONNECTED":
				connected <- true
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(15*time.Second, 60*time.Second))
	defer cancel()
	conn, err := a.Connect(ctx, weControl)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-connected:
	case <-time.After(testutil.Scale(10 * time.Second)):
		t.Fatal("pion never connected")
	}
	buf := make([]byte, 1500)
	for i := 0; i < 20; i++ {
		msg := []byte(fmt.Sprintf("hello pion %d", i))
		conn.Write(msg)
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("got %q", buf[:n])
		}
	}
}

func TestPionControlling(t *testing.T) { testPion(t, true) }
func TestPionControlled(t *testing.T)  { testPion(t, false) }

func TestRelayViaPionTURN(t *testing.T) {
	bin := os.Getenv("RADLIB_PION")
	if bin == "" {
		t.Skip("RADLIB_PION not set")
	}
	cmd := exec.Command(bin, "turnserver")
	stdin, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cmd.Wait() }()
	line, _ := bufio.NewReader(out).ReadString('\n')
	addr := strings.TrimSpace(strings.TrimPrefix(line, "READY "))
	for _, transport := range []string{"udp", "tcp"} {
		t.Run(transport, func(t *testing.T) {
			ca := loopCfg()
			ca.Policy = PolicyRelay
			ca.Servers = []Server{{URLs: []string{"turn:" + addr + "?transport=" + transport}, Username: "user", Credential: "pass"}}
			a, b := link(t, ca, loopCfg())
			x, y := connectBoth(t, a, b, true, false)
			pingPong(t, x, y)
			l, _, _ := a.SelectedPair()
			if l.Type != Relay {
				t.Fatalf("selected local %v", l)
			}
		})
	}
}
