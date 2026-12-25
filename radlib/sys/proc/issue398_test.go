package proc

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// kinfoProcC is macOS's struct kinfo_proc field by field, from XNU's
// bsd/sys/proc.h (extern_proc) and bsd/sys/sysctl.h (eproc), with the C
// compiler's padding written out as blank fields. binary.Write packs it,
// so the bytes are the C layout on every test machine, and the offsets
// come from the field order and not from the parser's constants.
type kinfoProcC struct {
	// kp_proc
	StartSec                     int64 // p_un.p_starttime
	StartUsec                    int32
	_                            [4]byte
	Vmspace, Sigacts             uint64
	Flag                         int32
	Stat                         int8
	_                            [3]byte
	PID, Oppid, Dupfd            int32
	_                            [4]byte
	UserStack, ExitThread        uint64
	Debugger, Sigwait            int32
	Estcpu                       uint32
	Cpticks                      int32
	Pctcpu                       uint32
	_                            [4]byte
	Wchan, Wmesg                 uint64
	Swtime, Slptime              uint32
	Realtimer                    [4]uint64 // two timevals
	Rtime                        [2]uint64
	Uticks, Sticks, Iticks       uint64
	Traceflag                    int32
	_                            [4]byte
	Tracep                       uint64
	Siglist                      int32
	_                            [4]byte
	Textvp                       uint64
	Holdcnt                      int32
	Sigmask, Sigignore, Sigcatch uint32
	Priority, Usrpri             uint8
	Nice                         int8
	Comm                         [17]byte // MAXCOMLEN+1
	_                            [4]byte
	Pgrp, Addr                   uint64
	Xstat, Acflag                uint16
	_                            [4]byte
	Ru                           uint64
	// kp_eproc
	Paddr, Sess              uint64
	PcLock                   [72]byte // e_pcred
	PcUcred                  uint64
	Ruid, Svuid, Rgid, Svgid uint32
	PcRefcnt                 int32
	_                        [4]byte
	CrRef                    int32 // e_ucred
	CrUID                    uint32
	CrNgroups                int16
	_                        [2]byte
	CrGroups                 [16]uint32
	_                        [4]byte
	VMDummy                  int32 // e_vm
	_                        [4]byte
	VMDummy2                 uint64
	VMDummy3                 [5]int32
	_                        [4]byte
	VMDummy4                 [3]uint64
	Ppid, Pgid               int32
	Jobc                     int16
	_                        [2]byte
	Tdev, Tpgid              int32
	_                        [4]byte
	Tsess                    uint64
	EWmesg                   [8]byte
	Xsize                    int32
	Xrssize, Xccount, Xswrss int16
	_                        [2]byte
	Eflag                    int32
	Login                    [12]byte
	Spare                    [4]int32
	_                        [4]byte
}

func kinfoBytes(t *testing.T, c kinfoProcC) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, c); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestParseKinfoProc(t *testing.T) {
	c := kinfoProcC{
		StartSec: 1798182000, StartUsec: 123456,
		Stat: 2, PID: 4321, Oppid: 7,
		Ruid: 501, Svuid: 502, CrUID: 248, // the effective user is wanted
		CrNgroups: 1,
		Ppid:      77, Pgid: 4300,
	}
	copy(c.Comm[:], "sixteen-bytes-ab")
	b := kinfoBytes(t, c)
	if len(b) != 648 { // sizeof(struct kinfo_proc)
		t.Fatalf("the test's struct is %d bytes", len(b))
	}
	k, ok := parseKinfoProc(b, 4321)
	if !ok {
		t.Fatal("not parsed")
	}
	want := kinfoFields{ppid: 77, pgid: 4300, uid: 248, comm: "sixteen-bytes-ab", start: time.Unix(1798182000, 123456000)}
	if k != want {
		t.Errorf("got %+v, want %+v", k, want)
	}

	c.Stat, c.Comm = 5, [17]byte{'s', 'h'}
	if k, ok := parseKinfoProc(kinfoBytes(t, c), 4321); !ok || !k.zombie || k.comm != "sh" {
		t.Errorf("zombie: %+v, %v", k, ok)
	}

	// No process: sysctl returns no bytes. Never part of a structure,
	// two of them, or another PID's.
	for _, bad := range [][]byte{nil, b[:647], append(b[:648:648], 0), append(b[:648:648], b...)} {
		if _, ok := parseKinfoProc(bad, 4321); ok {
			t.Errorf("accepted %d bytes", len(bad))
		}
	}
	if _, ok := parseKinfoProc(b, 4322); ok {
		t.Error("accepted another PID's structure")
	}
}

func TestLongName(t *testing.T) {
	const comm = "sixteen-bytes-ab"
	long := comm + strings.Repeat("c", 30)
	for _, tc := range []struct{ comm, exe, want string }{
		{comm, "/usr/libexec/" + comm + "cdef", comm + "cdef"},
		{comm, "/usr/libexec/" + comm, comm},
		{comm, "/usr/libexec/" + long, long[:32]},
		{comm, "/usr/libexec/another-program-altogether", comm},
		{comm, "", comm},
		// A short name is whole, whatever the path says.
		{"top", "/usr/bin/top-renamed", "top"},
		{"", "/usr/bin/top", ""},
	} {
		if got := longName(tc.comm, tc.exe); got != tc.want {
			t.Errorf("longName(%q, %q) = %q, want %q", tc.comm, tc.exe, got, tc.want)
		}
	}
}
