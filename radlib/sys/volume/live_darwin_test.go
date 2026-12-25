//go:build darwin && !ios

package volume_test

// Live tests: the package against mount(8), df(1), diskutil(8) and, for
// Watch, a small disk image of the test's own. With
// RADLIB_VOLUME_LIVE=1 only.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/volume"
)

func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_VOLUME_LIVE") != "1" {
		t.Skip("set RADLIB_VOLUME_LIVE=1 to compare with the system's tools")
	}
}

// liveRun runs a system tool in the C locale, giving it stdin. A tool
// that is missing or refuses is logged and reported as false.
func liveRun(t *testing.T, stdin, name string, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: %s %q: %v: %s", name, args, err, stderr.String())
		return "", false
	}
	return string(out), true
}

// livePlist decodes a property list a tool printed, by way of plutil.
func livePlist(t *testing.T, plist string, v any) bool {
	t.Helper()
	out, ok := liveRun(t, plist, "/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	if !ok {
		return false
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Logf("not compared: plutil's JSON: %v", err)
		return false
	}
	return true
}

type liveMount struct {
	device, fstype string
	flags          []string
}

var liveMountLine = regexp.MustCompile(`^(.*?) on (/.*) \(([^()]*)\)$`)

// liveMounts is mount(8)'s list by mount point; a later mount hides an
// earlier one.
func liveMounts(t *testing.T) (map[string]liveMount, bool) {
	t.Helper()
	out, ok := liveRun(t, "", "/sbin/mount")
	if !ok {
		return nil, false
	}
	m := map[string]liveMount{}
	for line := range strings.SplitSeq(out, "\n") {
		if f := liveMountLine.FindStringSubmatch(line); f != nil {
			flags := strings.Split(f[3], ", ")
			m[f[2]] = liveMount{device: f[1], fstype: flags[0], flags: flags[1:]}
		} else if line != "" {
			t.Errorf("mount line not understood: %q", line)
		}
	}
	return m, true
}

// volume is what the package should say of a mount, Removable aside,
// which mount(8) does not print.
func (m liveMount) volume(point string) volume.Volume {
	has := func(f string) bool { return slices.Contains(m.flags, f) }
	pseudo := m.fstype == "devfs" || m.fstype == "autofs" || m.fstype == "nullfs"
	v := volume.Volume{
		MountPoint: point, Device: m.device, Type: m.fstype,
		ReadOnly: has("read-only"),
		Network:  !has("local") && !pseudo,
		System:   (has("nobrowse") || pseudo) && point != "/",
	}
	if rest, ok := strings.CutPrefix(point, "/Volumes/"); ok && !strings.Contains(rest, "/") {
		v.Label = rest
	}
	return v
}

type liveDFRow struct{ total, avail uint64 } // bytes

var liveDFLine = regexp.MustCompile(`^.*?\s+(\d+)\s+\d+\s+(-?\d+)\s+\d+%\s+(/.*)$`)

// liveDF is df(1)'s table by mount point, for all file systems or for
// the one holding path.
func liveDF(t *testing.T, path ...string) (map[string]liveDFRow, bool) {
	t.Helper()
	out, ok := liveRun(t, "", "/bin/df", append([]string{"-kP"}, path...)...)
	if !ok {
		return nil, false
	}
	m := map[string]liveDFRow{}
	for line := range strings.SplitSeq(out, "\n") {
		if f := liveDFLine.FindStringSubmatch(line); f != nil {
			total, _ := strconv.ParseUint(f[1], 10, 64)
			avail, _ := strconv.ParseInt(f[2], 10, 64)
			m[f[3]] = liveDFRow{total * 1024, uint64(max(avail, 0)) * 1024}
		}
	}
	return m, true
}

// liveSpace compares SpaceOf(point) with df's rows before and after it.
func liveSpace(t *testing.T, point string, sp volume.Space, before, after liveDFRow) {
	t.Helper()
	t.Logf("%s: SpaceOf total %d free %d available %d; df total %d available %d then %d",
		point, sp.Total, sp.Free, sp.Available, before.total, before.avail, after.avail)
	if d := int64(sp.Total) - int64(before.total); d < -1<<20 || d > 1<<20 {
		t.Errorf("%s: total %d, df says %d", point, sp.Total, before.total)
	}
	slack := max(uint64(256<<20), sp.Total/200)
	lo, hi := min(before.avail, after.avail), max(before.avail, after.avail)
	if sp.Available+slack < lo || sp.Available > hi+slack {
		t.Errorf("%s: available %d, df says %d to %d", point, sp.Available, lo, hi)
	}
	if sp.Free > sp.Total || sp.Available > sp.Free {
		t.Errorf("%s: total %d, free %d, available %d", point, sp.Total, sp.Free, sp.Available)
	}
}

func TestLiveVolumeList(t *testing.T) {
	liveGate(t)
	before, ok := liveMounts(t)
	vols, err := volume.List()
	if err != nil {
		t.Fatal(err)
	}
	after, ok2 := liveMounts(t)
	for _, v := range vols {
		t.Logf("List: %+v", v)
	}
	if !ok || !ok2 {
		t.Skip("mount(8) not available")
	}
	listed := map[string]volume.Volume{}
	for _, v := range vols {
		if _, dup := listed[v.MountPoint]; dup {
			t.Errorf("%s listed twice", v.MountPoint)
		}
		listed[v.MountPoint] = v
		if _, a := before[v.MountPoint]; !a {
			if _, b := after[v.MountPoint]; !b {
				t.Errorf("%s is listed, mount(8) does not have it", v.MountPoint)
			}
		}
	}
	for point, m := range before {
		if _, still := after[point]; !still {
			continue
		}
		got, ok := listed[point]
		if !ok {
			t.Errorf("mount(8) has %s, List does not", point)
			continue
		}
		want := m.volume(point)
		want.Removable = got.Removable
		if got != want {
			t.Errorf("%s:\n  List  %+v\n  mount %+v (%q)", point, got, want, m.flags)
		}
	}

	for _, v := range vols {
		if v.Network || v.Type == "devfs" || v.Type == "autofs" || v.Type == "nullfs" {
			continue
		}
		plist, ok := liveRun(t, "", "/usr/sbin/diskutil", "info", "-plist", v.MountPoint)
		var d struct {
			DeviceNode, FilesystemType, VolumeName, BusProtocol, VirtualOrPhysical string
			Internal                                                               *bool
			RemovableMedia                                                         bool
		}
		if !ok || !livePlist(t, plist, &d) {
			continue
		}
		internal := "unknown"
		if d.Internal != nil {
			internal = strconv.FormatBool(*d.Internal)
		}
		t.Logf("diskutil %s: device %s type %s name %q internal %s removable media %v bus %q %s; List removable %v label %q",
			v.MountPoint, d.DeviceNode, d.FilesystemType, d.VolumeName, internal, d.RemovableMedia, d.BusProtocol, d.VirtualOrPhysical, v.Removable, v.Label)
		if strings.HasPrefix(d.DeviceNode, "/dev/") && d.DeviceNode != v.Device {
			t.Errorf("%s: device %s, diskutil says %s", v.MountPoint, v.Device, d.DeviceNode)
		}
		if d.FilesystemType != "" && d.FilesystemType != v.Type {
			t.Errorf("%s: type %s, diskutil says %s", v.MountPoint, v.Type, d.FilesystemType)
		}
		if d.Internal != nil {
			// A card in a built-in reader is removable media in an
			// internal drive.
			want := !*d.Internal || d.RemovableMedia || d.BusProtocol == "Disk Image"
			if v.Removable != want {
				t.Errorf("%s: Removable %v, diskutil: internal %v, removable media %v, bus %q",
					v.MountPoint, v.Removable, *d.Internal, d.RemovableMedia, d.BusProtocol)
			}
		}
	}

	dfBefore, ok := liveDF(t)
	if !ok {
		return
	}
	spaces := map[string]volume.Space{}
	for _, v := range vols {
		if _, has := dfBefore[v.MountPoint]; !has || v.Network {
			continue
		}
		sp, err := volume.SpaceOf(v.MountPoint)
		if err != nil {
			t.Errorf("SpaceOf(%s): %v", v.MountPoint, err)
			continue
		}
		spaces[v.MountPoint] = sp
	}
	dfAfter, ok := liveDF(t)
	if !ok {
		return
	}
	for point, sp := range spaces {
		if after, has := dfAfter[point]; has {
			liveSpace(t, point, sp, dfBefore[point], after)
		}
	}
}

func TestLiveVolumeContaining(t *testing.T) {
	liveGate(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/System", link); err != nil {
		t.Fatal(err)
	}
	paths := []string{"/", "/System", "/Applications", "/private/tmp", "/dev", os.TempDir(), dir, file, link}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, home)
	}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, exe)
	}
	for _, p := range paths {
		v, err := volume.Containing(p)
		if err != nil {
			t.Errorf("Containing(%s): %v", p, err)
			continue
		}
		rows, ok := liveDF(t, p)
		if !ok || len(rows) != 1 {
			continue
		}
		for point := range rows {
			t.Logf("Containing(%s) = %s; df says %s", p, v.MountPoint, point)
			if v.MountPoint != point {
				t.Errorf("Containing(%s) = %s, df says %s", p, v.MountPoint, point)
			}
		}
	}
	if _, err := volume.Containing(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Containing of nothing: %v", err)
	}
	of, err := volume.SpaceOf(file)
	if err != nil {
		t.Fatal(err)
	}
	if on, err := volume.SpaceOf(dir); err != nil || on.Total != of.Total {
		t.Errorf("SpaceOf file %+v, folder %+v, %v", of, on, err)
	}
}

// liveEvent waits for the event of that kind at point.
func liveEvent(t *testing.T, events <-chan volume.Event, kind volume.EventKind, point string) volume.Volume {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatal("Watch's channel closed")
			}
			t.Logf("event: %v %+v", e.Kind, e.Volume)
			if e.Kind == kind && e.Volume.MountPoint == point {
				return e.Volume
			}
		case <-timeout:
			t.Fatalf("no %v event for %s", kind, point)
		}
	}
}

func TestLiveVolumeWatch(t *testing.T) {
	liveGate(t)
	const hdiutil = "/usr/bin/hdiutil"
	name := fmt.Sprintf("radlibLive%d", os.Getpid())
	point := "/Volumes/" + name
	if _, err := os.Lstat(point); err == nil {
		t.Skipf("%s exists already", point)
	}
	image := filepath.Join(t.TempDir(), "live.dmg") // made before the detaching cleanup, removed after it
	if _, ok := liveRun(t, "", hdiutil, "create", "-size", "10m", "-fs", "HFS+", "-volname", name, "-quiet", image); !ok {
		t.Skip("no disk image to mount")
	}

	// attached is what to detach: the image's whole device, or its mount
	// point when the device is not known; empty once detached.
	attached := ""
	detach := func() bool {
		if attached == "" {
			return true
		}
		for _, args := range [][]string{{"detach", attached}, {"detach", attached, "-force"}} {
			if _, ok := liveRun(t, "", hdiutil, args...); ok {
				attached = ""
				return true
			}
			time.Sleep(time.Second)
		}
		return false
	}
	t.Cleanup(func() {
		if !detach() {
			t.Errorf("the test's disk image is still attached as %s: hdiutil detach %s -force", attached, attached)
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := volume.Watch(ctx, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	for _, readOnly := range []bool{false, true} {
		args := []string{"attach", "-nobrowse", "-noautoopen", "-plist"}
		if readOnly {
			args = append(args, "-readonly")
		}
		plist, ok := liveRun(t, "", hdiutil, append(args, image)...)
		if !ok {
			if _, err := os.Lstat(point); err == nil {
				attached = point // mounted all the same
			}
			t.Skip("the disk image cannot be attached")
		}
		attached = point
		var got struct {
			Entities []struct {
				Dev   string `json:"dev-entry"`
				Mount string `json:"mount-point"`
			} `json:"system-entities"`
		}
		part := ""
		if livePlist(t, plist, &got) {
			for _, e := range got.Entities {
				if e.Dev != "" && (attached == point || len(e.Dev) < len(attached)) {
					attached = e.Dev // the whole disk has the shortest name
				}
				if e.Mount == point {
					part = e.Dev
				}
			}
		}

		v := liveEvent(t, events, volume.Added, point)
		want := volume.Volume{MountPoint: point, Device: part, Type: "hfs", Label: name,
			ReadOnly: readOnly, Removable: true, System: true}
		if part == "" {
			want.Device = v.Device
		}
		if v != want {
			t.Errorf("added:\n  got  %+v\n  want %+v", v, want)
		}
		if mounts, ok := liveMounts(t); ok {
			m, has := mounts[point]
			if !has {
				t.Errorf("mount(8) does not have %s", point)
			} else if w := m.volume(point); w.ReadOnly != v.ReadOnly || w.Device != v.Device || w.Type != v.Type || w.System != v.System {
				t.Errorf("mount(8) says %+v of %+v", w, v)
			}
		}
		// Only the mount point is looked at: opening files on a disk
		// image may ask the user for access to removable volumes.
		if c, err := volume.Containing(point); err != nil || c != v {
			t.Errorf("Containing(%s) = %+v, %v", point, c, err)
		}
		if before, ok := liveDF(t, point); ok {
			sp, err := volume.SpaceOf(point)
			if err != nil {
				t.Error(err)
			} else if after, ok := liveDF(t, point); ok {
				liveSpace(t, point, sp, before[point], after[point])
				if sp.Total < 8<<20 || sp.Total > 11<<20 {
					t.Errorf("a 10 MiB image has %d bytes", sp.Total)
				}
			}
		}

		if !detach() {
			t.Fatal("cannot detach the disk image")
		}
		if gone := liveEvent(t, events, volume.Removed, point); gone != v {
			t.Errorf("removed %+v, added %+v", gone, v)
		}
	}

	cancel()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("Watch's channel stayed open after its context ended")
		}
	}
}
