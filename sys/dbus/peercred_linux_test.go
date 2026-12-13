//go:build linux

package dbus

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// peerHelperEnv makes the test binary act as a peer: listen on the named
// Unix socket, print "ready", serve one connection, exit.
const peerHelperEnv = "RADLIB_DBUS_PEERCRED_LISTEN"

const foreignUID = 65534 // nobody

// A peer running as another user: PeerUID must report that user, not ours
// (nor our gid or the peer's gid). Needs root to start the peer as nobody,
// so it skips otherwise.
func TestPeerUIDForeign(t *testing.T) {
	if sock := os.Getenv(peerHelperEnv); sock != "" {
		peerHelper(sock)
		return
	}
	if os.Getuid() != 0 {
		t.Skip("needs root to start a peer as another user")
	}
	// A short, world-accessible directory (socket paths are limited to
	// about 100 bytes) holding a copy of the test binary nobody can run.
	dir, err := os.MkdirTemp("", "pc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "peer.test")
	if err := copyFile(os.Args[0], bin); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s")
	cmd := exec.Command(bin, "-test.run=^TestPeerUIDForeign$")
	cmd.Env = append(os.Environ(), peerHelperEnv+"="+sock, "TMPDIR="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: foreignUID, Gid: foreignUID + 1}}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start a peer as another user:", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Skipf("peer did not start (%q, %v); the test binary may not be runnable as uid %d", line, err, foreignUID)
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid, err := (&Conn{conn: c}).PeerUID()
	if err != nil || uid != foreignUID {
		t.Fatalf("PeerUID = %d, %v; want %d", uid, err, foreignUID)
	}
}

func peerHelper(sock string) {
	l, err := net.Listen("unix", sock)
	if err != nil {
		os.Stderr.WriteString("peer: " + err.Error() + "\n")
		os.Exit(1)
	}
	os.Stdout.WriteString("ready\n")
	if c, err := l.Accept(); err == nil {
		io.Copy(io.Discard, c) // until the test closes its end
		c.Close()
	}
	l.Close()
	os.Exit(0)
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}
