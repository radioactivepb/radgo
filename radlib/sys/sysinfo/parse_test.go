package sysinfo

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf16"
)

func sysinfoFile(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func TestSysinfoHostLinux(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/os-release": sysinfoFile(`# comment
NAME="Ubuntu"
VERSION_ID="24.04"
ID=ubuntu
PRETTY_NAME="Ubuntu 24.04.1 LTS"
BUILD_ID='rolling'
`),
		"proc/sys/kernel/osrelease":          sysinfoFile("6.8.0-45-generic\n"),
		"sys/class/dmi/id/sys_vendor":        sysinfoFile("LENOVO\n"),
		"sys/class/dmi/id/product_name":      sysinfoFile("To be filled by O.E.M.\n"),
		"sys/firmware/devicetree/base/model": sysinfoFile("Raspberry Pi 4 Model B Rev 1.4\x00"),
	}
	h, err := linuxHost(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := Host{OSName: "Ubuntu", OSID: "ubuntu", OSVersion: "24.04", OSBuild: "rolling",
		PrettyName: "Ubuntu 24.04.1 LTS", Kernel: "6.8.0-45-generic",
		Vendor: "LENOVO", Model: "Raspberry Pi 4 Model B Rev 1.4"}
	if h != want {
		t.Fatalf("got %+v\nwant %+v", h, want)
	}

	// Fallback to /usr/lib/os-release and a pretty name built from parts.
	h, err = linuxHost(fstest.MapFS{"usr/lib/os-release": sysinfoFile("NAME=Arch\\ Linux\nVERSION_ID=1\n")})
	if err != nil || h.OSName != `Arch\ Linux` || h.PrettyName != `Arch\ Linux 1` || h.OSID != "linux" {
		t.Fatalf("fallback: %+v %v", h, err)
	}
	if _, err := linuxHost(fstest.MapFS{}); err == nil {
		t.Fatal("empty tree: want error")
	}
}

func TestSysinfoOSReleaseQuoting(t *testing.T) {
	m := parseOSRelease([]byte("A=\"x \\\"y\\\" \\$z\"\nB='a\\b'\nC=\"\nbad line\n=v\n"))
	if m["A"] != `x "y" $z` || m["B"] != `a\b` || m["C"] != `"` {
		t.Fatalf("%q", m)
	}
	if _, ok := m[""]; ok {
		t.Fatal("empty key kept")
	}
}

func TestSysinfoMeminfo(t *testing.T) {
	m, err := parseMeminfo([]byte(`MemTotal:       16000000 kB
MemFree:         1000000 kB
MemAvailable:    9000000 kB
SwapTotal:       2000000 kB
SwapFree:        1500000 kB
`))
	if err != nil {
		t.Fatal(err)
	}
	const k = 1024
	want := Memory{Total: 16e6 * k, Available: 9e6 * k, Free: 1e6 * k, Used: 7e6 * k, SwapTotal: 2e6 * k, SwapFree: 1.5e6 * k}
	if m != want {
		t.Fatalf("got %+v want %+v", m, want)
	}
	// Old kernels without MemAvailable; Shmem larger than the rest.
	m, err = parseMeminfo([]byte("MemTotal: 100 kB\nMemFree: 10 kB\nBuffers: 5 kB\nCached: 20 kB\nShmem: 500 kB\n"))
	if err != nil || m.Available != 0 || m.Used != 100*k {
		t.Fatalf("fallback: %+v %v", m, err)
	}
	if _, err := parseMeminfo([]byte("MemFree: 1 kB\n")); err == nil {
		t.Fatal("no MemTotal: want error")
	}
}

func TestSysinfoCPUInfo(t *testing.T) {
	x86 := ""
	for i := range 8 {
		x86 += "processor\t: " + string(rune('0'+i)) + "\nmodel name\t: AMD Ryzen 7 5800X 8-Core Processor\nphysical id\t: 0\ncore id\t\t: " + string(rune('0'+i/2)) + "\n\n"
	}
	c := parseCPUInfo([]byte(x86))
	if c != (CPU{Model: "AMD Ryzen 7 5800X 8-Core Processor", Cores: 4, Threads: 8}) {
		t.Fatalf("x86: %+v", c)
	}
	arm := "processor\t: 0\nBogoMIPS\t: 108\n\nprocessor\t: 1\nBogoMIPS\t: 108\n\nHardware\t: BCM2835\nModel\t\t: Raspberry Pi 4\n"
	if c := parseCPUInfo([]byte(arm)); c != (CPU{Cores: 2, Threads: 2}) {
		t.Fatalf("arm: board names are not the processor: %+v", c)
	}
	riscv := "processor\t: 0\nhart\t\t: 0\nisa\t\t: rv64imafdc\nuarch\t\t: sifive,u74-mc\n"
	if c := parseCPUInfo([]byte(riscv)); c != (CPU{Model: "sifive,u74-mc", Cores: 1, Threads: 1}) {
		t.Fatalf("riscv: %+v", c)
	}
}

// TestSysinfoCPUTopology: POWER's cpuinfo has no core numbers and
// s390x's no lines this parser counts.
func TestSysinfoCPUTopology(t *testing.T) {
	// Two cores of four threads each.
	fsys := fstest.MapFS{"sys/devices/system/cpu/cpufreq/x": sysinfoFile(""), "sys/devices/system/cpu/cpuidle/x": sysinfoFile("")}
	stat := "cpu  1 1 1 1\n"
	ppc := ""
	for i := range 8 {
		n := string(rune('0' + i))
		fsys["sys/devices/system/cpu/cpu"+n+"/topology/thread_siblings_list"] = sysinfoFile([]string{"0-3\n", "4-7\n"}[i/4])
		ppc += "processor\t: " + n + "\ncpu\t\t: POWER9\n\n"
		stat += "cpu" + n + " 1 1 1 1\n"
	}
	want := CPU{Cores: 2, Threads: 8}
	if c := linuxCPU(fsys, parseCPUInfo([]byte(ppc)), []byte(stat)); c != want {
		t.Errorf("ppc64le: %+v", c)
	}
	s390 := "vendor_id       : IBM/S390\n# processors    : 8\nprocessor 0: version = FF\nprocessor 1: version = FF\n"
	if c := linuxCPU(fsys, parseCPUInfo([]byte(s390)), []byte(stat)); c != want {
		t.Errorf("s390x: %+v", c)
	}
	// No sysfs, or one that does not describe every processor: cpuinfo's
	// answer stands.
	want = CPU{Cores: 8, Threads: 8}
	if c := linuxCPU(fstest.MapFS{}, parseCPUInfo([]byte(ppc)), []byte(stat)); c != want {
		t.Errorf("no sysfs: %+v", c)
	}
	delete(fsys, "sys/devices/system/cpu/cpu7/topology/thread_siblings_list")
	if c := linuxCPU(fsys, parseCPUInfo([]byte(ppc)), []byte(stat)); c != want {
		t.Errorf("partial sysfs: %+v", c)
	}
}

func TestSysinfoStat(t *testing.T) {
	total, per, err := parseStat([]byte(`cpu  100 10 50 800 20 5 5 10 0 0
cpu0 50 5 25 400 10 3 2 5 0 0
cpu1 50 5 25 400 10 2 3 5 0 0
intr 12345
ctxt 999
`))
	if err != nil {
		t.Fatal(err)
	}
	ms := func(n int) time.Duration { return time.Duration(n) * 10 * time.Millisecond }
	want := CPUTimes{User: ms(100), Nice: ms(10), System: ms(50), Idle: ms(800), IOWait: ms(20), IRQ: ms(10), Steal: ms(10)}
	if total != want || len(per) != 2 || per[1].IRQ != ms(5) {
		t.Fatalf("got %+v %+v", total, per)
	}
	if total.Total() != ms(1000) || total.Busy() != ms(180) {
		t.Fatalf("total %v busy %v", total.Total(), total.Busy())
	}
	if _, _, err := parseStat([]byte("intr 1\n")); err == nil {
		t.Fatal("no cpu line: want error")
	}
	// Huge counters are capped so Total (eight terms) cannot overflow.
	huge := "cpu  " + strings.Repeat("18446744073709551615 ", 10) + "\n"
	total, _, err = parseStat([]byte(huge))
	if err != nil || total.User != maxCPUState-maxCPUState%clockTick || total.Total() <= 0 || total.Busy() <= 0 {
		t.Fatalf("huge: %+v total %v %v", total, total.Total(), err)
	}
}

func TestSysinfoUsage(t *testing.T) {
	a := CPUTimes{User: 100, Idle: 100}
	b := CPUTimes{User: 175, Idle: 125}
	if u := b.UsageSince(a); u != 75 {
		t.Fatalf("usage %v", u)
	}
	if u := a.UsageSince(b); u != 0 {
		t.Fatalf("backwards %v", u)
	}
	if u := a.UsageSince(a); u != 0 {
		t.Fatalf("no time %v", u)
	}
	u := usageBetween(a, b, []CPUTimes{a, a}, []CPUTimes{b, a})
	if u.Total != 75 || len(u.PerCore) != 2 || u.PerCore[0] != 75 || u.PerCore[1] != 0 {
		t.Fatalf("%+v", u)
	}
	// A processor coming online between reads: no per-core figures.
	if u := usageBetween(a, b, []CPUTimes{a}, []CPUTimes{b, b}); u.PerCore != nil {
		t.Fatalf("%+v", u)
	}
}

func TestSysinfoLoadUptime(t *testing.T) {
	l, err := parseLoadavg([]byte("0.52 1.25 2.00 3/1234 5678\n"))
	if err != nil || l != (Load{0.52, 1.25, 2}) {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := parseLoadavg([]byte("0.5 x 1")); err == nil {
		t.Fatal("want error")
	}
	d, err := parseUptime([]byte("12345.67 40000.00\n"))
	if err != nil || d != 12345670*time.Millisecond {
		t.Fatalf("%v %v", d, err)
	}
	for _, bad := range []string{"", "-1 0", "NaN 0", "1e300 0"} {
		if _, err := parseUptime([]byte(bad)); err == nil {
			t.Fatalf("%q: want error", bad)
		}
	}
}

func TestSysinfoDiskstats(t *testing.T) {
	fsys := fstest.MapFS{
		"sys/block/sda/dev":     sysinfoFile("8:0\n"),
		"sys/block/nvme0n1/dev": sysinfoFile("259:0\n"),
		"sys/block/loop0/dev":   sysinfoFile("7:0\n"),
		"sys/block/zram0/dev":   sysinfoFile("252:0\n"),
		"sys/block/dm-0/dev":    sysinfoFile("253:0\n"),
		"sys/block/md127/dev":   sysinfoFile("9:127\n"),
	}
	disks, err := linuxDisks(fsys)
	if err != nil {
		t.Fatal(err)
	}
	out := parseDiskstats([]byte(`   7       0 loop0 10 0 20 1 0 0 0 0 0 1 1 0 0 0 0 0 0
   8       0 sda 100 5 2000 300 50 2 800 400 0 600 700 0 0 0 0 0 0
   8       1 sda1 90 5 1900 290 50 2 800 400 0 590 690 0 0 0 0 0 0
 259       0 nvme0n1 1 0 8 1 2 0 16 2 0 3 3
 252       0 zram0 1 0 8 1 2 0 16 2 0 3 3 0 0 0
 253       0 dm-0 100 5 2000 300 50 2 800 400 0 600 700 0 0 0 0 0 0
   9     127 md127 100 5 2000 300 50 2 800 400 0 600 700 0 0 0 0 0 0
`), func(n string) bool { return disks[n] })
	if len(out) != 2 {
		t.Fatalf("%+v", out)
	}
	want := DiskIO{Name: "sda", Reads: 100, Writes: 50, ReadBytes: 2000 * 512, WriteBytes: 800 * 512,
		ReadTime: 300 * time.Millisecond, WriteTime: 400 * time.Millisecond, BusyTime: 600 * time.Millisecond}
	if out[0] != want || out[1].Name != "nvme0n1" || out[1].WriteBytes != 16*512 {
		t.Fatalf("got %+v", out)
	}
}

func TestSysinfoNetDev(t *testing.T) {
	out := parseNetDev([]byte(`Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000   10    0    0    0     0          0         0 1000   10    0    0    0     0       0          0
  eth0:2000 20 1 2 0 0 0 0 3000 30 3 4 0 0 0 0
 short: 1 2 3
`))
	want := NetIO{Name: "eth0", RecvBytes: 2000, RecvPackets: 20, RecvErrors: 1, RecvDrops: 2,
		SentBytes: 3000, SentPackets: 30, SentErrors: 3, SentDrops: 4}
	if len(out) != 2 || out[0].Name != "lo" || out[1] != want {
		t.Fatalf("%+v", out)
	}
}

func TestSysinfoHwmon(t *testing.T) {
	fsys := fstest.MapFS{
		"sys/class/hwmon/hwmon0/name":        sysinfoFile("k10temp\n"),
		"sys/class/hwmon/hwmon0/temp1_input": sysinfoFile("45125\n"),
		"sys/class/hwmon/hwmon0/temp1_label": sysinfoFile("Tctl\n"),
		"sys/class/hwmon/hwmon0/temp1_crit":  sysinfoFile("100000\n"),
		"sys/class/hwmon/hwmon0/temp2_input": sysinfoFile(""), // not reading
		"sys/class/hwmon/hwmon1/name":        sysinfoFile("thinkpad\n"),
		"sys/class/hwmon/hwmon1/fan1_input":  sysinfoFile("2400\n"),
		"sys/class/hwmon/hwmon1/in0_input":   sysinfoFile("1200\n"),
	}
	s, err := hwmonSensors(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 {
		t.Fatalf("%+v", s)
	}
	if s[0] != (Sensor{Kind: Temperature, Chip: "k10temp", Label: "Tctl", Value: 45.125, Critical: 100}) {
		t.Fatalf("%+v", s[0])
	}
	if s[1] != (Sensor{Kind: Fan, Chip: "thinkpad", Label: "fan1", Value: 2400}) {
		t.Fatalf("%+v", s[1])
	}
	if s, err := hwmonSensors(fstest.MapFS{}); s != nil || err != nil {
		t.Fatalf("no hwmon: %v %v", s, err)
	}
	if Fan.String() != "fan" || SensorKind(9).String() != "SensorKind(9)" {
		t.Fatal("String")
	}
}

func TestSysinfoReadLimited(t *testing.T) {
	fsys := fstest.MapFS{"big": sysinfoFile(strings.Repeat("x", 11))}
	if _, err := readLimited(fsys, "big", 10); !errors.Is(err, errTooLarge) {
		t.Fatalf("got %v", err)
	}
	if b, err := readLimited(fsys, "big", 11); err != nil || len(b) != 11 {
		t.Fatalf("%d %v", len(b), err)
	}
}

func sysinfoIfMsg(typ byte, idx uint16, ipackets, ibytes, obytes uint64) []byte {
	m := make([]byte, sizeofIfMsghdr2+16) // trailing addresses
	binary.LittleEndian.PutUint16(m, uint16(len(m)))
	m[3] = typ
	binary.LittleEndian.PutUint16(m[12:], idx)
	d := m[ifmData64Offset:]
	binary.LittleEndian.PutUint64(d[24:], ipackets)
	binary.LittleEndian.PutUint64(d[64:], ibytes)
	binary.LittleEndian.PutUint64(d[72:], obytes)
	return m
}

func TestSysinfoIfList2(t *testing.T) {
	var rib []byte
	rib = append(rib, sysinfoIfMsg(rtmIfInfo2, 1, 5, 100, 200)...)
	rib = append(rib, sysinfoIfMsg(0x0c, 1, 0, 0, 0)...) // RTM_NEWADDR
	rib = append(rib, sysinfoIfMsg(rtmIfInfo2, 7, 1, 2, 3)...)
	rib = append(rib, 0xff, 0x00, 0, 0) // truncated message
	out := parseIfList2(rib, map[int]string{1: "lo0"}, nil)
	if len(out) != 2 || out[0] != (NetIO{Name: "lo0", RecvPackets: 5, RecvBytes: 100, SentBytes: 200}) || out[1].Name != "if7" {
		t.Fatalf("%+v", out)
	}
}

// The dump's byte counts are cut to 32 bits and rounded to KiB; the
// struct ifmibdata of the interface has them whole.
func TestSysinfoIfList2FullCounts(t *testing.T) {
	const in, out = 5<<32 + 1234, 7<<32 + 99
	msg := sysinfoIfMsg(rtmIfInfo2, 4, 1, 1024, 2048)
	mib := make([]byte, sizeofIfmibdata)
	copy(mib, "en0")
	d := mib[ifmibDataOffset:]
	binary.LittleEndian.PutUint64(d[24:], 11)
	binary.LittleEndian.PutUint64(d[64:], in)
	binary.LittleEndian.PutUint64(d[72:], out)
	got := parseIfList2(msg, map[int]string{4: "en0"}, func(i int) []byte {
		if i != 4 {
			t.Errorf("index %d", i)
		}
		return mib
	})
	if len(got) != 1 || got[0] != (NetIO{Name: "en0", RecvPackets: 11, RecvBytes: in, SentBytes: out}) {
		t.Fatalf("%+v", got)
	}
	// An answer too short to be the struct leaves the dump's counts.
	got = parseIfList2(msg, nil, func(int) []byte { return mib[:sizeofIfmibdata-1] })
	if len(got) != 1 || got[0].RecvBytes != 1024 || got[0].SentBytes != 2048 {
		t.Fatalf("%+v", got)
	}
	if sizeofIfmibdata != 180 || sizeofIfMsghdr2 != 160 {
		t.Errorf("sizes %d %d", sizeofIfmibdata, sizeofIfMsghdr2)
	}
}

func TestSysinfoPageFiles(t *testing.T) {
	record := func(next, total, used uint32, name int) []byte {
		b := make([]byte, 16+name)
		binary.LittleEndian.PutUint32(b[0:], next)
		binary.LittleEndian.PutUint32(b[4:], total)
		binary.LittleEndian.PutUint32(b[8:], used)
		binary.LittleEndian.PutUint32(b[12:], used) // peak
		return b
	}
	b := append(record(16+40, 1000, 30, 40), record(0, 500, 900, 40)...)
	if total, used := parsePageFiles(b); total != 1500 || used != 530 {
		t.Errorf("total %d, used %d", total, used)
	}
	for _, bad := range [][]byte{nil, b[:15], record(8, 10, 1, 0), record(1<<31, 10, 1, 0)} {
		if total, used := parsePageFiles(bad); total > 10 || used > total {
			t.Errorf("parsePageFiles(%v) = %d, %d", bad, total, used)
		}
	}
}

func TestSysinfoMachineArch(t *testing.T) {
	for m, want := range map[uint16]string{0x8664: "amd64", 0xaa64: "arm64", 0x14c: "386", 0x1c4: "arm", 0: ""} {
		if got := machineArch(m); got != want {
			t.Errorf("machineArch(%#x) = %q, want %q", m, got, want)
		}
	}
}

func sysinfoIfRow(alias string, flags byte, typ uint32, in, out uint64) []byte {
	r := make([]byte, sizeofMibIfRow2)
	for i, c := range utf16.Encode([]rune(alias)) {
		binary.LittleEndian.PutUint16(r[28+2*i:], c)
	}
	binary.LittleEndian.PutUint32(r[1128:], typ)
	r[1152] = flags
	binary.LittleEndian.PutUint64(r[1208:], in)
	binary.LittleEndian.PutUint64(r[1216:], 3)
	binary.LittleEndian.PutUint64(r[1224:], 4)
	binary.LittleEndian.PutUint64(r[1280:], out)
	return r
}

func TestSysinfoIfRows(t *testing.T) {
	var rows []byte
	rows = append(rows, sysinfoIfRow("Ethernet", 0x01, 6, 1000, 2000)...)
	rows = append(rows, sysinfoIfRow("Ethernet-WFP Native MAC Layer LightWeight Filter-0000", 0x03, 6, 1000, 2000)...)
	rows = append(rows, sysinfoIfRow("Teredo", 0, 131, 0, 0)...)
	rows = append(rows, sysinfoIfRow("Loopback Pseudo-Interface 1", 0, ifTypeSoftwareLoopback, 0, 0)...)
	out := parseIfRows(rows)
	if len(out) != 2 || out[0] != (NetIO{Name: "Ethernet", RecvBytes: 1000, SentBytes: 2000, RecvPackets: 7}) ||
		out[1].Name != "Loopback Pseudo-Interface 1" {
		t.Fatalf("%+v", out)
	}
}

func TestSysinfoArchName(t *testing.T) {
	for in, want := range map[string]string{"x86_64": "amd64", "aarch64": "arm64", "i686": "386", "armv7l": "arm", "riscv64": "riscv64"} {
		if got := archName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func FuzzSysinfoParsers(f *testing.F) {
	f.Add([]byte("MemTotal: 10 kB\nNAME=\"x\"\ncpu 1 2 3 4\nprocessor : 0\ncore id : 0\n  8 0 sda 1 2 3 4 5 6 7 8 9 10 11\neth0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		parseOSRelease(b)
		if m, err := parseMeminfo(b); err == nil && (m.Available > m.Total || m.Used > m.Total) {
			t.Fatalf("%+v", m)
		}
		if c := parseCPUInfo(b); c.Cores > c.Threads {
			t.Fatalf("%+v", c)
		}
		parseStat(b)
		parseLoadavg(b)
		parseUptime(b)
		parseDiskstats(b, func(string) bool { return true })
		parseNetDev(b)
		parseIfList2(b, nil, func(int) []byte { return b })
		parsePageFiles(b)
		parseIfRows(b)
	})
}
