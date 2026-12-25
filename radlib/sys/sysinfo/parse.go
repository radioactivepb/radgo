package sysinfo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// The Linux sources are parsed from an fs.FS rooted at "/", so the tests
// can feed fixture trees; the parsers build on every system.

// Limits on what is read from /proc and /sys.
const (
	maxFileSize = 4 << 20 // cpuinfo of a 1000-thread machine is ~1.5 MiB
	maxSmall    = 64 << 10
	maxEntries  = 8192 // processors, disks, interfaces, sensors
	maxHwmon    = 256
	clockTick   = 10 * time.Millisecond // USER_HZ, 100 on every Linux ABI
	// maxCPUState caps each CPU time a counter turns into, so that
	// CPUTimes.Total (at most eight such terms) cannot overflow: about
	// 36 years.
	maxCPUState = time.Duration(1<<63-1) / 8
	sectorSize  = 512 // /proc/diskstats sectors
)

var errTooLarge = errors.New("sysinfo: file too large")

func readLimited(fsys fs.FS, name string, max int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%w: %s", errTooLarge, name)
	}
	return b, nil
}

// readLine returns the first line of a small file, trimmed, or "".
func readLine(fsys fs.FS, name string) string {
	b, err := readLimited(fsys, name, maxSmall)
	if err != nil {
		return ""
	}
	b, _, _ = bytes.Cut(b, []byte{'\n'})
	b, _, _ = bytes.Cut(b, []byte{0}) // device-tree strings end in NUL
	return strings.TrimSpace(string(b))
}

// parseOSRelease parses os-release(5): KEY=value lines, values optionally
// quoted with shell quoting.
func parseOSRelease(b []byte) map[string]string {
	m := map[string]string{}
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" || len(m) >= 256 {
			continue
		}
		m[k] = unquoteOSRelease(v)
	}
	return m
}

func unquoteOSRelease(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		q := v[0]
		v = v[1 : len(v)-1]
		if q == '\'' {
			return v
		}
		var sb strings.Builder
		for i := 0; i < len(v); i++ {
			if v[i] == '\\' && i+1 < len(v) && strings.IndexByte("\"\\$`", v[i+1]) >= 0 {
				i++
			}
			sb.WriteByte(v[i])
		}
		return sb.String()
	}
	return v
}

// placeholder model and vendor strings firmware leaves unset.
var dmiPlaceholders = []string{
	"to be filled by o.e.m.", "system product name", "system manufacturer",
	"default string", "not applicable", "not specified", "none", "o.e.m.", "oem",
	"to be filled by oem", "type1productconfigid",
}

func cleanDMI(s string) string {
	if slices.Contains(dmiPlaceholders, strings.ToLower(s)) {
		return ""
	}
	return s
}

func linuxHost(fsys fs.FS) (Host, error) {
	var h Host
	b, err := readLimited(fsys, "etc/os-release", maxSmall)
	if err != nil {
		b, err = readLimited(fsys, "usr/lib/os-release", maxSmall)
	}
	if err == nil {
		m := parseOSRelease(b)
		h.OSName = m["NAME"]
		h.OSID = m["ID"]
		h.OSVersion = m["VERSION_ID"]
		h.OSBuild = m["BUILD_ID"]
		h.PrettyName = m["PRETTY_NAME"]
	}
	if h.OSName == "" {
		h.OSName = "Linux"
	}
	if h.OSID == "" {
		h.OSID = "linux"
	}
	if h.PrettyName == "" {
		h.PrettyName = strings.TrimSpace(h.OSName + " " + h.OSVersion)
	}
	h.Kernel = readLine(fsys, "proc/sys/kernel/osrelease")
	h.Vendor = cleanDMI(readLine(fsys, "sys/class/dmi/id/sys_vendor"))
	h.Model = cleanDMI(readLine(fsys, "sys/class/dmi/id/product_name"))
	if h.Model == "" {
		h.Model = readLine(fsys, "sys/firmware/devicetree/base/model")
	}
	if err != nil && h.Kernel == "" {
		return h, fmt.Errorf("sysinfo: host: %w", err)
	}
	return h, nil
}

// parseMeminfo parses /proc/meminfo (values in kB).
func parseMeminfo(b []byte) (Memory, error) {
	vals := map[string]uint64{}
	for line := range strings.SplitSeq(string(b), "\n") {
		k, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		vals[k] = n
	}
	total, ok := vals["MemTotal"]
	if !ok || total == 0 {
		return Memory{}, errors.New("sysinfo: meminfo: no MemTotal")
	}
	m := Memory{Total: total, Free: vals["MemFree"], SwapTotal: vals["SwapTotal"], SwapFree: vals["SwapFree"]}
	if a, ok := vals["MemAvailable"]; ok {
		m.Available = a
	} else { // kernels before 3.14
		m.Available = m.Free + vals["Buffers"] + vals["Cached"] + vals["SReclaimable"]
		m.Available -= min(m.Available, vals["Shmem"])
	}
	m.Available = min(m.Available, m.Total)
	m.Free = min(m.Free, m.Total)
	m.SwapFree = min(m.SwapFree, m.SwapTotal)
	m.Used = m.Total - m.Available
	return m, nil
}

// parseCPUInfo parses /proc/cpuinfo.
func parseCPUInfo(b []byte) CPU {
	var c CPU
	type core struct{ pkg, id string }
	cores := map[core]bool{}
	var cur core
	hasCore := false
	model := ""
	for line := range strings.SplitSeq(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			if strings.TrimSpace(line) == "" && cur.id != "" && len(cores) < maxEntries {
				cores[cur] = true
				cur = core{}
			}
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			c.Threads++
		case "model name", "cpu model", "uarch":
			// x86 (and some ARM kernels) say "model name"; MIPS "cpu
			// model"; RISC-V "uarch". The first "model name" wins over
			// the others. ARM's "Model" and "Hardware" lines name the
			// board or SoC, not the processor (Host.Model has the
			// board), so they are not used.
			if model == "" || (k == "model name" && c.Model == "") {
				model = v
				if k == "model name" {
					c.Model = v
				}
			}
		case "physical id":
			cur.pkg = v
		case "core id":
			cur.id = v
			hasCore = true
		}
	}
	if cur.id != "" && len(cores) < maxEntries {
		cores[cur] = true
	}
	if c.Model == "" {
		c.Model = model
	}
	c.Cores = c.Threads
	if hasCore && len(cores) > 0 && len(cores) <= c.Threads {
		c.Cores = len(cores)
	}
	return c
}

// linuxCPU completes what cpuinfo says. Its form differs by
// architecture: s390x numbers its processors in a way not counted above,
// and ARM, POWER and others give no core numbers, so the threads come
// from /proc/stat where needed and the cores from sysfs's topology, as
// lscpu's do.
func linuxCPU(fsys fs.FS, c CPU, stat []byte) CPU {
	_, perCore, _ := parseStat(stat)
	if c.Threads == 0 {
		c.Threads = len(perCore)
		c.Cores = c.Threads
	}
	const dir = "sys/devices/system/cpu"
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return c
	}
	cores := map[string]bool{}
	seen := 0
	for _, e := range ents {
		n, ok := strings.CutPrefix(e.Name(), "cpu")
		if !ok || n == "" || strings.Trim(n, "0123456789") != "" || seen >= maxEntries {
			continue
		}
		// The threads of one core have the same list. A processor that
		// is offline has no topology.
		if siblings := readLine(fsys, path.Join(dir, e.Name(), "topology/thread_siblings_list")); siblings != "" {
			cores[siblings] = true
			seen++
		}
	}
	// Only when every processor counted was described.
	if seen == c.Threads && len(cores) > 0 {
		c.Cores = len(cores)
	}
	return c
}

// parseStat parses the cpu lines of /proc/stat.
func parseStat(b []byte) (total CPUTimes, perCore []CPUTimes, err error) {
	found := false
	for line := range strings.SplitSeq(string(b), "\n") {
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		var v [8]uint64
		for i := 0; i < len(v) && i+1 < len(f); i++ {
			v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
		}
		d := func(n uint64) time.Duration { return time.Duration(min(n, uint64(maxCPUState/clockTick))) * clockTick }
		t := CPUTimes{User: d(v[0]), Nice: d(v[1]), System: d(v[2]), Idle: d(v[3]),
			IOWait: d(v[4]), IRQ: d(v[5]) + d(v[6]), Steal: d(v[7])}
		if f[0] == "cpu" {
			total, found = t, true
		} else if len(perCore) < maxEntries {
			perCore = append(perCore, t)
		}
	}
	if !found {
		return total, nil, errors.New("sysinfo: /proc/stat: no cpu line")
	}
	return total, perCore, nil
}

func parseLoadavg(b []byte) (Load, error) {
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return Load{}, errors.New("sysinfo: malformed loadavg")
	}
	var v [3]float64
	for i := range v {
		x, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return Load{}, fmt.Errorf("sysinfo: malformed loadavg: %w", err)
		}
		v[i] = x
	}
	return Load{v[0], v[1], v[2]}, nil
}

func parseUptime(b []byte) (time.Duration, error) {
	f := strings.Fields(string(b))
	if len(f) < 1 {
		return 0, errors.New("sysinfo: malformed uptime")
	}
	s, err := strconv.ParseFloat(f[0], 64)
	if err != nil || !(s >= 0 && s <= 1e9) {
		return 0, errors.New("sysinfo: malformed uptime")
	}
	return time.Duration(s * float64(time.Second)), nil
}

// parseDiskstats parses /proc/diskstats, keeping the devices for which
// keep returns true.
func parseDiskstats(b []byte, keep func(string) bool) []DiskIO {
	var out []DiskIO
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || !keep(f[2]) {
			continue
		}
		n := func(i int) uint64 { v, _ := strconv.ParseUint(f[i], 10, 64); return v }
		ms := func(i int) time.Duration { return time.Duration(min(n(i), 1<<40)) * time.Millisecond }
		out = append(out, DiskIO{
			Name:       f[2],
			Reads:      n(3),
			ReadBytes:  n(5) * sectorSize,
			ReadTime:   ms(6),
			Writes:     n(7),
			WriteBytes: n(9) * sectorSize,
			WriteTime:  ms(10),
			BusyTime:   ms(12),
		})
		if len(out) >= maxEntries {
			break
		}
	}
	return out
}

// linuxDisks lists whole disks from /sys/block, without loop, RAM and
// zram devices, and without device-mapper (dm-*: LVM, LUKS) and software
// RAID (md*) devices, whose I/O is counted again on the disks under
// them.
func linuxDisks(fsys fs.FS) (map[string]bool, error) {
	ents, err := fs.ReadDir(fsys, "sys/block")
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "zram") ||
			strings.HasPrefix(n, "dm-") || strings.HasPrefix(n, "md") {
			continue
		}
		m[n] = true
	}
	return m, nil
}

// parseNetDev parses /proc/net/dev.
func parseNetDev(b []byte) []NetIO {
	var out []NetIO
	for line := range strings.SplitSeq(string(b), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		n := func(i int) uint64 { v, _ := strconv.ParseUint(f[i], 10, 64); return v }
		out = append(out, NetIO{
			Name:      strings.TrimSpace(name),
			RecvBytes: n(0), RecvPackets: n(1), RecvErrors: n(2), RecvDrops: n(3),
			SentBytes: n(8), SentPackets: n(9), SentErrors: n(10), SentDrops: n(11),
		})
		if len(out) >= maxEntries {
			break
		}
	}
	return out
}

// hwmonSensors reads /sys/class/hwmon: tempN_input in millidegrees,
// fanN_input in RPM, with optional _label, _max and _crit.
func hwmonSensors(fsys fs.FS) ([]Sensor, error) {
	const dir = "sys/class/hwmon"
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("sysinfo: sensors: %w", err)
	}
	var out []Sensor
	for i, e := range ents {
		if i >= maxHwmon {
			break
		}
		base := path.Join(dir, e.Name())
		files, err := fs.ReadDir(fsys, base)
		if err != nil {
			continue
		}
		chip := readLine(fsys, path.Join(base, "name"))
		for _, fe := range files {
			name := fe.Name()
			stem, ok := strings.CutSuffix(name, "_input")
			if !ok {
				continue
			}
			var kind SensorKind
			var scale float64
			switch {
			case strings.HasPrefix(stem, "temp"):
				kind, scale = Temperature, 1000
			case strings.HasPrefix(stem, "fan"):
				kind, scale = Fan, 1
			default:
				continue
			}
			num := func(suffix string) (float64, bool) {
				s := readLine(fsys, path.Join(base, stem+suffix))
				v, err := strconv.ParseFloat(s, 64)
				return v / scale, err == nil
			}
			v, ok := num("_input")
			if !ok {
				continue // a sensor that is present but not reading (EAGAIN, ENODATA)
			}
			s := Sensor{Kind: kind, Chip: chip, Label: readLine(fsys, path.Join(base, stem+"_label")), Value: v}
			if s.Label == "" {
				s.Label = stem
			}
			s.High, _ = num("_max")
			s.Critical, _ = num("_crit")
			out = append(out, s)
			if len(out) >= maxEntries {
				return out, nil
			}
		}
	}
	return out, nil
}

// Interface counter records of macOS and Windows, parsed here so the
// tests run everywhere.
const (
	rtmIfInfo2      = 0x12
	ifmData64Offset = 32 // if_msghdr2.ifm_data
	sizeofIfData64  = 128
	sizeofIfMsghdr2 = ifmData64Offset + sizeofIfData64

	// struct ifmibdata (<net/if_mib.h>): a name of 16 bytes, nine
	// 32-bit fields, then an if_data64, which is packed to 4 bytes.
	ifmibDataOffset = 16 + 9*4
	sizeofIfmibdata = ifmibDataOffset + sizeofIfData64

	sizeofMibIfRow2        = 1352
	ifTypeSoftwareLoopback = 24
	ifFlagFilterInterface  = 0x02
)

// parseIfList2 reads the RTM_IFINFO2 messages of a NET_RT_IFLIST2 dump:
// struct if_msghdr2 followed by addresses, each message ifm_msglen long.
//
// The byte counts of that dump are cut to 32 bits and rounded down to
// whole KiB for every program that is not Apple's own. mib returns the
// struct ifmibdata of the interface with that index, whose counts are
// whole; where it returns nothing usable, the dump's are kept.
func parseIfList2(b []byte, names map[int]string, mib func(index int) []byte) []NetIO {
	var out []NetIO
	for len(b) >= 4 && len(out) < maxEntries {
		l := int(binary.LittleEndian.Uint16(b))
		if l < 4 || l > len(b) {
			break
		}
		msg := b[:l]
		b = b[l:]
		if msg[3] != rtmIfInfo2 || l < sizeofIfMsghdr2 {
			continue
		}
		idx := int(binary.LittleEndian.Uint16(msg[12:]))
		d := msg[ifmData64Offset:]
		if mib != nil {
			if m := mib(idx); len(m) >= sizeofIfmibdata {
				d = m[ifmibDataOffset:]
			}
		}
		name := names[idx]
		if name == "" {
			name = fmt.Sprintf("if%d", idx)
		}
		n := ifData64(d)
		n.Name = name
		out = append(out, n)
	}
	return out
}

// ifData64 reads the counters of a struct if_data64 (<net/if_var.h>):
// 8 bytes of u_char fields, mtu, metric, baudrate, then ipackets at 24,
// ierrors, opackets, oerrors, collisions, ibytes at 64, obytes, imcasts,
// omcasts, iqdrops at 96. d holds at least sizeofIfData64 bytes.
func ifData64(d []byte) NetIO {
	u := func(o int) uint64 { return binary.LittleEndian.Uint64(d[o:]) }
	return NetIO{
		RecvPackets: u(24), RecvErrors: u(32), SentPackets: u(40), SentErrors: u(48),
		RecvBytes: u(64), SentBytes: u(72), RecvDrops: u(96),
	}
}

// parseIfRows reads MIB_IF_ROW2 records (offsets from netioapi.h).
func parseIfRows(rows []byte) []NetIO {
	var out []NetIO
	for off := 0; off+sizeofMibIfRow2 <= len(rows); off += sizeofMibIfRow2 {
		r := rows[off : off+sizeofMibIfRow2]
		typ := binary.LittleEndian.Uint32(r[1128:])
		if r[1152]&ifFlagFilterInterface != 0 {
			continue
		}
		u := func(o int) uint64 { return binary.LittleEndian.Uint64(r[o:]) }
		io := NetIO{
			Name:      utf16Field(r[28:542]),
			RecvBytes: u(1208), RecvPackets: u(1216) + u(1224), RecvDrops: u(1232), RecvErrors: u(1240),
			SentBytes: u(1280), SentPackets: u(1288) + u(1296), SentDrops: u(1304), SentErrors: u(1312),
		}
		if io.Name == "" || (typ != ifTypeSoftwareLoopback && io.RecvBytes == 0 && io.SentBytes == 0) {
			continue // the many idle pseudo-interfaces (ISATAP, Teredo, kernel debug)
		}
		out = append(out, io)
	}
	return out
}

func utf16Field(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// parsePageFiles sums the sizes of Windows' page files and how much of
// them is in use, in pages, from the SYSTEM_PAGEFILE_INFORMATION records
// in b: NextEntryOffset, TotalSize, TotalInUse, PeakUsage (32 bits
// each), then the file's name.
func parsePageFiles(b []byte) (total, used uint64) {
	for range maxEntries {
		if len(b) < 16 {
			break
		}
		next := binary.LittleEndian.Uint32(b)
		t := uint64(binary.LittleEndian.Uint32(b[4:]))
		total += t
		used += min(t, uint64(binary.LittleEndian.Uint32(b[8:])))
		if next < 16 || uint64(next) > uint64(len(b)) {
			break
		}
		b = b[next:]
	}
	return total, used
}

// machineArch maps a Windows IMAGE_FILE_MACHINE_* value to GOARCH, or ""
// for one it does not know.
func machineArch(m uint16) string {
	switch m {
	case 0x8664:
		return "amd64"
	case 0xaa64:
		return "arm64"
	case 0x014c:
		return "386"
	case 0x01c0, 0x01c4:
		return "arm"
	}
	return ""
}
