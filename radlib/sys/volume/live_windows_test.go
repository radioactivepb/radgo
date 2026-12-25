//go:build windows

package volume_test

// Live tests: the package against Win32_LogicalDisk, Get-PSDrive and
// Get-Volume. With RADLIB_VOLUME_LIVE=1 only.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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

// livePS runs a PowerShell script that prints JSON and decodes it into
// v. A PowerShell that is missing or refuses is logged and reported as
// false. The script holds no double quotes.
func livePS(t *testing.T, script string, v any) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	script = "$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';" +
		"try{[Console]::OutputEncoding=[Text.Encoding]::UTF8}catch{};" + script
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: PowerShell: %v: %s", err, stderr.String())
		return false
	}
	out = bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff"))
	if err := json.Unmarshal(out, v); err != nil {
		t.Errorf("PowerShell's JSON: %v: %s", err, out)
		return false
	}
	return true
}

type liveDisks struct {
	Disks []struct {
		DeviceID, FileSystem, VolumeName, ProviderName string
		DriveType                                      int
		Size, FreeSpace                                uint64
	}
	Drives []struct {
		Name, Root string
		Used, Free uint64
	}
	Volumes []struct {
		Letter, UniqueId, FileSystemLabel string
		Size                              uint64
	}
}

func liveQuery(t *testing.T) (d liveDisks, ok bool) {
	t.Helper()
	ok = livePS(t, `$d = @(Get-CimInstance Win32_LogicalDisk | Select-Object DeviceID,DriveType,FileSystem,VolumeName,Size,FreeSpace,ProviderName);
$p = @(Get-PSDrive -PSProvider FileSystem | Select-Object Name,Root,Used,Free);
$v = @(); try { $v = @(Get-Volume | Where-Object DriveLetter | Select-Object @{n='Letter';e={[string]$_.DriveLetter}},UniqueId,FileSystemLabel,Size) } catch {};
ConvertTo-Json -Compress -Depth 4 -InputObject @{Disks=$d; Drives=$p; Volumes=$v}`, &d)
	return d, ok
}

func TestLiveVolumeList(t *testing.T) {
	liveGate(t)
	before, ok := liveQuery(t)
	vols, err := volume.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vols {
		t.Logf("List: %+v", v)
	}
	if !ok {
		t.Skip("PowerShell not available")
	}
	t.Logf("system: %+v", before)

	listed := map[string]volume.Volume{}
	for _, v := range vols {
		if len(v.MountPoint) != 3 || v.MountPoint[1:] != `:\` {
			t.Errorf("mount point %q", v.MountPoint)
			continue
		}
		listed[v.MountPoint[:2]] = v
	}

	known := map[string]bool{}
	for _, d := range before.Drives {
		if len(d.Root) == 3 {
			known[strings.ToUpper(d.Root[:2])] = true
		}
	}
	for _, d := range before.Disks {
		id := strings.ToUpper(d.DeviceID)
		known[id] = true
		v, ok := listed[id]
		network := d.DriveType == 4
		if !ok {
			if d.FileSystem != "" || network {
				t.Errorf("Win32_LogicalDisk has %s (type %d, %s), List does not", id, d.DriveType, d.FileSystem)
			}
			continue
		}
		if want := d.DriveType == 2 || d.DriveType == 5; v.Removable != want {
			t.Errorf("%s: Removable %v, drive type %d", id, v.Removable, d.DriveType)
		}
		if v.Network != network {
			t.Errorf("%s: Network %v, drive type %d", id, v.Network, d.DriveType)
		}
		if network {
			if !strings.EqualFold(v.Device, d.ProviderName) {
				t.Errorf("%s: device %q, mapped to %q", id, v.Device, d.ProviderName)
			}
			continue
		}
		if v.Type != d.FileSystem || v.Label != d.VolumeName {
			t.Errorf("%s: type %q label %q, Win32_LogicalDisk says %q %q", id, v.Type, v.Label, d.FileSystem, d.VolumeName)
		}
	}
	for id := range listed {
		if !known[id] {
			t.Errorf("%s is listed, neither Win32_LogicalDisk nor Get-PSDrive has it", id)
		}
	}
	for _, g := range before.Volumes {
		id := strings.ToUpper(g.Letter) + ":"
		v, ok := listed[id]
		if !ok || v.Network {
			continue
		}
		if !strings.EqualFold(v.Device, g.UniqueId) || v.Label != g.FileSystemLabel {
			t.Errorf("%s: device %q label %q, Get-Volume says %q %q", id, v.Device, v.Label, g.UniqueId, g.FileSystemLabel)
		}
	}

	spaces := map[string]volume.Space{}
	for id, v := range listed {
		if v.Network {
			continue
		}
		sp, err := volume.SpaceOf(v.MountPoint)
		if err != nil {
			t.Logf("SpaceOf(%s): %v", v.MountPoint, err)
			continue
		}
		spaces[id] = sp
	}
	after, ok := liveQuery(t)
	if !ok {
		return
	}
	for _, d := range before.Disks {
		id := strings.ToUpper(d.DeviceID)
		sp, has := spaces[id]
		if !has {
			if _, v := listed[id]; v && !listed[id].Network && d.Size > 0 {
				t.Errorf("SpaceOf(%s) failed, Win32_LogicalDisk says %d bytes", id, d.Size)
			}
			continue
		}
		free2 := d.FreeSpace
		for _, a := range after.Disks {
			if strings.EqualFold(a.DeviceID, id) {
				free2 = a.FreeSpace
			}
		}
		t.Logf("%s: SpaceOf total %d free %d available %d; Win32_LogicalDisk size %d free %d then %d",
			id, sp.Total, sp.Free, sp.Available, d.Size, d.FreeSpace, free2)
		if sp.Total != d.Size {
			t.Errorf("%s: total %d, Win32_LogicalDisk says %d", id, sp.Total, d.Size)
		}
		const slack = 512 << 20
		lo, hi := min(d.FreeSpace, free2), max(d.FreeSpace, free2)
		if sp.Free+slack < lo || sp.Free > hi+slack {
			t.Errorf("%s: free %d, Win32_LogicalDisk says %d to %d", id, sp.Free, lo, hi)
		}
		if sp.Available > sp.Free || sp.Free > sp.Total {
			t.Errorf("%s: total %d, free %d, available %d", id, sp.Total, sp.Free, sp.Available)
		}
		for _, p := range before.Drives {
			if strings.EqualFold(p.Root, id+`\`) && p.Used+p.Free > 0 {
				t.Logf("%s: Get-PSDrive used %d free %d", id, p.Used, p.Free)
				if sp.Free+slack < p.Free || sp.Free > p.Free+slack {
					t.Errorf("%s: free %d, Get-PSDrive says %d", id, sp.Free, p.Free)
				}
			}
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
	system := os.Getenv("SystemRoot")
	paths := []string{os.Getenv("SystemDrive") + `\`, system, strings.ToLower(system), filepath.ToSlash(system),
		filepath.Join(system, "explorer.exe"), dir, file}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, exe)
	}
	for _, p := range paths {
		v, err := volume.Containing(p)
		if err != nil {
			t.Errorf("Containing(%s): %v", p, err)
			continue
		}
		var root string
		if !livePS(t, `ConvertTo-Json -Compress -InputObject (Get-Item -Force -LiteralPath '`+
			strings.ReplaceAll(p, "'", "''")+`').PSDrive.Root`, &root) {
			root = filepath.VolumeName(p) + `\`
		}
		t.Logf("Containing(%s) = %s; the system says %s", p, v.MountPoint, root)
		if !strings.EqualFold(v.MountPoint, root) {
			t.Errorf("Containing(%s) = %s, want %s", p, v.MountPoint, root)
		}
		sp, err := volume.SpaceOf(p)
		if err != nil {
			t.Errorf("SpaceOf(%s): %v", p, err)
			continue
		}
		if on, err := volume.SpaceOf(v.MountPoint); err != nil || on.Total != sp.Total {
			t.Errorf("SpaceOf(%s) total %d, of its volume %+v, %v", p, sp.Total, on, err)
		}
	}
	if _, err := volume.Containing(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Containing of nothing: %v", err)
	}
	if _, err := volume.SpaceOf(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("SpaceOf of nothing: %v", err)
	}
}
