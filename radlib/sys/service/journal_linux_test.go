package service

import (
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// journalSink reads entries from a test journal socket, from the datagram
// or from a passed memfd.
type journalSink struct {
	t *testing.T
	c *net.UnixConn
}

func (s journalSink) next() (entry []byte, viaFD bool) {
	s.t.Helper()
	s.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	b := make([]byte, 1<<16)
	oob := make([]byte, 64)
	n, oobn, _, _, err := s.c.ReadMsgUnix(b, oob)
	if err != nil {
		s.t.Fatal(err)
	}
	if oobn == 0 {
		return b[:n], false
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(msgs) != 1 {
		s.t.Fatalf("control message: %v", err)
	}
	fds, err := syscall.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) != 1 {
		s.t.Fatalf("rights: %v", err)
	}
	f := os.NewFile(uintptr(fds[0]), "entry")
	defer f.Close()
	const fGetSeals = 1034
	seals, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fGetSeals, 0)
	if e != 0 || seals&(fSealWrite|fSealShrink|fSealGrow) != fSealWrite|fSealShrink|fSealGrow {
		s.t.Errorf("memfd seals %#x, %v", seals, e)
	}
	if n != 0 {
		s.t.Errorf("datagram with fd carries %d bytes", n)
	}
	data, err := io.ReadAll(io.NewSectionReader(f, 0, 1<<24))
	if err != nil {
		s.t.Fatal(err)
	}
	return data, true
}

func TestJournalConn(t *testing.T) {
	addr := filepath.Join(t.TempDir(), "journal")
	sink := journalSink{t, listenGram(t, addr)}
	j := &journalConn{addr: &net.UnixAddr{Name: addr, Net: "unixgram"}, memfdOver: 1000}
	defer func() {
		if j.conn != nil {
			j.conn.Close()
		}
	}()
	l := slog.New(newJournalHandler("svc", slog.LevelInfo, j.send))
	l.Info("small", "n", 1)
	b, fd := sink.next()
	if m := fieldsOf(t, b); fd || m["MESSAGE"] != "small" || m["N"] != "1" {
		t.Fatalf("small entry via fd %v: %v", fd, m)
	}
	big := strings.Repeat("y", 2000) + "\nend"
	l.Warn(big)
	b, fd = sink.next()
	if m := fieldsOf(t, b); !fd || m["MESSAGE"] != big || m["PRIORITY"] != "4" {
		t.Fatalf("big entry via fd %v: %q", fd, m["MESSAGE"])
	}
}

func TestJournalConnRealLimit(t *testing.T) {
	// Without the test threshold, an entry over the socket's datagram
	// limit (EMSGSIZE) goes through a memfd.
	addr := filepath.Join(t.TempDir(), "journal")
	sink := journalSink{t, listenGram(t, addr)}
	j := &journalConn{addr: &net.UnixAddr{Name: addr, Net: "unixgram"}}
	defer func() {
		if j.conn != nil {
			j.conn.Close()
		}
	}()
	msg := strings.Repeat("z", 512<<10)
	if err := j.send(encodeJournal(msg, nil, DefaultMaxLogEntry)); err != nil {
		t.Skip("large datagram not refused with EMSGSIZE here:", err)
	}
	sink.c.SetReadBuffer(1 << 20)
	b, _ := sink.next()
	if m := fieldsOf(t, b); m["MESSAGE"] != msg {
		t.Fatalf("message of %d bytes came back as %d", len(msg), len(m["MESSAGE"]))
	}
}

func TestJournalConnRedial(t *testing.T) {
	addr := filepath.Join(t.TempDir(), "journal")
	j := &journalConn{addr: &net.UnixAddr{Name: addr, Net: "unixgram"}}
	if err := j.send([]byte("MESSAGE=x\n")); err == nil {
		t.Fatal("send with no journal = nil")
	}
	sink := journalSink{t, listenGram(t, addr)}
	if err := j.send([]byte("MESSAGE=x\n")); err != nil {
		t.Fatalf("send after journal came up: %v", err)
	}
	defer j.conn.Close()
	if b, _ := sink.next(); string(b) != "MESSAGE=x\n" {
		t.Fatalf("got %q", b)
	}
}

func TestJournalWanted(t *testing.T) {
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("JOURNAL_STREAM", "")
	if journalWanted() {
		t.Fatal("journalWanted with no systemd variables")
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(2, &st); err != nil {
		t.Skip(err)
	}
	t.Setenv("JOURNAL_STREAM", strings.Join([]string{u64(uint64(st.Dev)), u64(uint64(st.Ino))}, ":"))
	if !journalWanted() {
		t.Error("JOURNAL_STREAM matching stderr not seen")
	}
	t.Setenv("JOURNAL_STREAM", "1:2")
	if journalWanted() {
		t.Error("JOURNAL_STREAM for another file accepted")
	}
}

func u64(v uint64) string { return strconv.FormatUint(v, 10) }
