//go:build darwin

package proc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests print PIDs, numbers and the names of system programs only,
// never a user name or a user's command line.

// psEntry is what ps says about one process.
type psEntry struct {
	pid, ppid, pgid int
	uid             uint32
	zombie          bool
	start           int64 // seconds; ps shows no less
	comm            string
}

// psList runs ps, which is setuid root and so reads every process. args
// select the processes.
func psList(t *testing.T, args ...string) []psEntry {
	t.Helper()
	c := exec.Command("/bin/ps", append(args, "-ww", "-o", "pid=,ppid=,pgid=,uid=,stat=,lstart=,ucomm=")...)
	c.Env = []string{"LC_ALL=C", "TZ=UTC"}
	out, err := c.Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	var list []psEntry
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 11 {
			continue
		}
		var n [4]int64
		for i := range n {
			if n[i], err = strconv.ParseInt(f[i], 10, 64); err != nil {
				t.Fatalf("ps: number %d of a line: %v", i, err)
			}
		}
		start, err := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(f[5:10], " "))
		if err != nil {
			t.Fatalf("ps: lstart: %v", err)
		}
		list = append(list, psEntry{
			pid: int(n[0]), ppid: int(n[1]), pgid: int(n[2]), uid: uint32(n[3]),
			zombie: strings.HasPrefix(f[4], "Z"), start: start.Unix(),
			comm: strings.Join(f[10:], " "),
		})
	}
	return list
}

// launchd is root's, so a normal user gets it from KERN_PROC_PID.
func TestProcDarwinFindLaunchd(t *testing.T) {
	ps := psList(t, "-p", "1")
	if len(ps) != 1 {
		t.Fatalf("ps gave %d lines for PID 1", len(ps))
	}
	p, err := Find(1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("euid %d: Find(1) = Name %q PPID %d PGID %d UID %d Start %v Exe %q",
		os.Geteuid(), p.Name, p.PPID, p.PGID, p.UID, p.Start.UTC(), p.Exe)
	w := ps[0]
	if p.PPID != w.ppid || p.PGID != w.pgid || uint32(p.UID) != w.uid || p.Start.Unix() != w.start || p.Name != w.comm {
		t.Errorf("ps says PPID %d PGID %d UID %d Start %v name %q", w.ppid, w.pgid, w.uid, time.Unix(w.start, 0).UTC(), w.comm)
	}
	if p.Zombie || p.User == "" {
		t.Errorf("Zombie = %v, User empty = %v", p.Zombie, p.User == "")
	}
	if p.Exe != "/sbin/launchd" {
		t.Errorf("Exe = %q", p.Exe)
	}
}

// Every process ps shows has its parent, group and user, whoever owns it.
func TestProcDarwinListAgainstPS(t *testing.T) {
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ps := psList(t, "-ax")
	byPID := map[int]Process{}
	for _, p := range list {
		byPID[p.PID] = p
	}
	var compared, others, long, bare, diff int
	for _, w := range ps {
		p, ok := byPID[w.pid]
		if !ok || w.pid == 0 {
			continue // ended or started in between
		}
		if p.UID < 0 {
			bare++
			t.Logf("PID %d: only the PID", w.pid)
			continue
		}
		if w.zombie || p.Zombie || p.Start.Unix() != w.start {
			continue // ended, or the PID is another process now
		}
		compared++
		if p.UID != os.Getuid() {
			others++
			if len(p.Name) > 16 {
				long++
			}
		}
		if p.PPID != w.ppid || p.PGID != w.pgid || uint32(p.UID) != w.uid || !strings.HasPrefix(p.Name, w.comm) {
			diff++
			t.Logf("PID %d: PPID %d/%d PGID %d/%d UID %d/%d, name differs: %v",
				w.pid, p.PPID, w.ppid, p.PGID, w.pgid, uint32(p.UID), w.uid, !strings.HasPrefix(p.Name, w.comm))
		}
	}
	t.Logf("compared %d processes, %d of other users (%d of those with a name over 16 bytes); %d differ, %d with only the PID",
		compared, others, long, diff, bare)
	// A process may exec or be reparented between the two snapshots.
	if compared == 0 || others == 0 || diff > 3 || bare > 3 {
		t.Errorf("compared %d, others %d, %d differ, %d with only the PID", compared, others, diff, bare)
	}
}

// A setuid program the caller started runs as another user: top.
func TestProcDarwinSetuidChild(t *testing.T) {
	const top = "/usr/bin/top"
	fi, err := os.Stat(top)
	if err != nil || fi.Mode()&os.ModeSetuid == 0 {
		t.Skipf("%s is not a setuid program here", top)
	}
	c := exec.Command(top, "-l", "30", "-s", "1") // ends by itself
	before := time.Now()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Process.Kill()
		c.Wait()
	})
	p, err := Find(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("top: Name %q PPID %d PGID %d UID %d Exe %q CPU %v RSS %d args %d",
		p.Name, p.PPID, p.PGID, p.UID, p.Exe, p.CPU, p.RSS, len(p.Args))
	if p.Name != "top" || p.PPID != os.Getpid() || p.PGID != syscall.Getpgrp() || p.UID != 0 || p.Exe != top {
		t.Errorf("want Name \"top\" PPID %d PGID %d UID 0 Exe %q", os.Getpid(), syscall.Getpgrp(), top)
	}
	if d := p.Start.Sub(before); d < -time.Second || d > 10*time.Second {
		t.Errorf("Start %v after it was started", d)
	}
}

func TestProcDarwinZombie(t *testing.T) {
	c := exec.Command("/usr/bin/true")
	before := time.Now()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Wait() // reaps the zombie once the test is done with it
	var p Process
	var err error
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p, err = Find(c.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		if p.Zombie || time.Now().After(end) {
			break
		}
	}
	if !p.Zombie || p.PPID != os.Getpid() || p.UID != os.Getuid() || p.Name != "true" {
		t.Errorf("Zombie %v PPID %d UID %d Name %q; want true %d %d \"true\"", p.Zombie, p.PPID, p.UID, p.Name, os.Getpid(), os.Getuid())
	}
	if d := p.Start.Sub(before); d < -time.Second || d > 10*time.Second {
		t.Errorf("Start %v after it was started", d)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := WaitExit(ctx, c.Process.Pid); err != nil {
		t.Errorf("WaitExit on a zombie: %v", err)
	}
}

// What another user's process gets from kinfo_proc must be what the
// owner gets from libproc. No test can start another user's process, so
// compare the two on processes of our own, with names on both sides of
// the 16 bytes kinfo_proc holds and of the 32 that Find gives.
func TestProcDarwinKinfoAsLibproc(t *testing.T) {
	f, err := libc()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"short", "sixteen-bytes-ab", "a-name-of-24-bytes-abcde", "a-name-of-more-than-32-bytes-abcdefghij"} {
		exe := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(exe, bin, 0o755); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(exe, "-test.run=^$")
		c.Env = append(os.Environ(), procHelperEnv+"=sleep")
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			c.Process.Kill()
			c.Wait()
		})
		procReadPIDs(t, out) // wait until it runs
		want, err := Find(c.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		k, ok := kinfoProc(f, c.Process.Pid)
		if !ok {
			t.Fatalf("%s: no kinfo_proc", name)
		}
		got := readKinfo(f, c.Process.Pid, k, userNames{})
		if got.PID != want.PID || got.PPID != want.PPID || got.PGID != want.PGID || got.UID != want.UID ||
			got.User != want.User || !got.Start.Equal(want.Start) || got.Zombie != want.Zombie ||
			got.Name != want.Name || got.Exe != want.Exe {
			t.Errorf("%s: PPID %d/%d PGID %d/%d UID %d/%d Start %v/%v Name %q/%q, users equal %v, paths equal %v",
				name, got.PPID, want.PPID, got.PGID, want.PGID, got.UID, want.UID, got.Start, want.Start,
				got.Name, want.Name, got.User == want.User, got.Exe == want.Exe)
		}
		t.Logf("%s: Name %q", name, got.Name)
	}
	if _, ok := kinfoProc(f, 1<<30); ok {
		t.Error("kinfo_proc for a PID no process has")
	}
}
