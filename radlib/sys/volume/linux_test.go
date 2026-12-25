//go:build linux

package volume

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestVolumeLabelsAndRemovable(t *testing.T) {
	root := t.TempDir()
	dev := filepath.Join(root, "dev")
	labels := filepath.Join(dev, "disk", "by-label")
	os.MkdirAll(labels, 0o755)
	for _, n := range []string{"sda1", "sdb1"} {
		os.WriteFile(filepath.Join(dev, n), nil, 0o644)
	}
	os.Symlink("../../sdb1", filepath.Join(labels, `USB\x20STICK`))
	os.Symlink("../../gone", filepath.Join(labels, "dangling"))
	m := readLabels(labels)
	if len(m) != 1 || m[filepath.Join(dev, "sdb1")] != "USB STICK" {
		t.Fatalf("labels %q", m)
	}
	if len(readLabels(filepath.Join(root, "none"))) != 0 {
		t.Fatal("labels from a missing folder")
	}

	// /sys/dev/block/8:1 → ../../devices/.../block/sda/sda1, and so on.
	sys := filepath.Join(root, "sys")
	devices := filepath.Join(sys, "devices")
	mk := func(p string, files map[string]string) {
		os.MkdirAll(filepath.Join(devices, p), 0o755)
		for k, v := range files {
			os.WriteFile(filepath.Join(devices, p, k), []byte(v), 0o644)
		}
	}
	mk("pci0/ata1/block/sda", map[string]string{"removable": "0\n"})
	mk("pci0/ata1/block/sda/sda1", map[string]string{"partition": "1\n"})
	mk("pci0/usb2/2-1/block/sdb", map[string]string{"removable": "0\n"})
	mk("pci0/usb2/2-1/block/sdb/sdb1", map[string]string{"partition": "1\n"})
	mk("pci0/sdhci/block/mmcblk0", map[string]string{"removable": "1\n"})
	mk("pci0/sdhci/block/mmcblk0/mmcblk0p1", map[string]string{"partition": "1\n"})
	blk := filepath.Join(sys, "dev", "block")
	os.MkdirAll(blk, 0o755)
	link := func(dev, p string) { os.Symlink(filepath.Join("..", "..", "devices", p), filepath.Join(blk, dev)) }
	link("8:1", "pci0/ata1/block/sda/sda1")
	link("8:17", "pci0/usb2/2-1/block/sdb/sdb1")
	link("179:1", "pci0/sdhci/block/mmcblk0/mmcblk0p1")
	// An unlocked LUKS partition on the USB stick, and one on the fixed
	// disk: dm devices are virtual, their disks are under slaves/.
	for dm, under := range map[string]string{"dm-0": "pci0/usb2/2-1/block/sdb/sdb1", "dm-1": "pci0/ata1/block/sda/sda1"} {
		mk("virtual/block/"+dm+"/slaves", nil)
		os.Symlink(filepath.Join(devices, under), filepath.Join(devices, "virtual/block", dm, "slaves", filepath.Base(under)))
	}
	link("253:0", "virtual/block/dm-0")
	link("253:1", "virtual/block/dm-1")
	old := sysBlockDir
	sysBlockDir = blk
	defer func() { sysBlockDir = old }()
	for dev, want := range map[string]bool{"8:1": false, "8:17": true, "179:1": true, "253:0": true, "253:1": false, "9:9": false, "../8:1": false, "": false} {
		if got := removable(dev); got != want {
			t.Errorf("removable(%q) = %v", dev, got)
		}
	}
}

func TestVolumeListLive(t *testing.T) {
	vols, err := List()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range vols {
		if v.MountPoint == "/" {
			found = true
			if v.System {
				t.Error("/ is System")
			}
		}
		if v.MountPoint == "/proc" && !v.System {
			t.Error("/proc is not System")
		}
	}
	if !found {
		t.Fatalf("no / in %+v", vols)
	}
	dir := t.TempDir()
	v, err := Containing(dir)
	if err != nil || v.MountPoint == "" {
		t.Fatalf("Containing: %+v %v", v, err)
	}
	if _, err := Containing(filepath.Join(dir, "missing")); err == nil {
		t.Error("Containing a missing path")
	}
	sp, err := SpaceOf(dir)
	if err != nil {
		t.Fatal(err)
	}
	if sp.Total == 0 || sp.Free > sp.Total || sp.Available > sp.Free {
		t.Errorf("space %+v", sp)
	}
	if _, err := SpaceOf(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("SpaceOf a missing path: %v", err)
	}
}

func TestVolumeListMissingTable(t *testing.T) {
	old := mountinfoPath
	mountinfoPath = filepath.Join(t.TempDir(), "none")
	defer func() { mountinfoPath = old }()
	if _, err := List(); err == nil {
		t.Fatal("no error")
	}
	if _, err := Watch(context.Background(), 0); err == nil {
		t.Fatal("Watch: no error")
	}
}

// TestVolumeNamespace runs volumeNamespaceChild in a new user and mount
// namespace, where it may mount a tmpfs without touching the system's
// mounts, and checks what List, SpaceOf and Watch make of it.
func TestVolumeNamespace(t *testing.T) {
	if os.Getenv("VOLUME_TEST_CHILD") == "1" {
		volumeNamespaceChild(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestVolumeNamespace$", "-test.v")
	cmd.Env = append(os.Environ(), "VOLUME_TEST_CHILD=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	out, err := cmd.CombinedOutput()
	if err != nil && strings.Contains(err.Error(), "fork/exec") {
		t.Skip("no user namespaces:", err)
	}
	if strings.Contains(string(out), "SKIP-NS") {
		t.Skip("mount not allowed in a user namespace")
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

func volumeNamespaceChild(t *testing.T) {
	// Nothing done here may reach the parent namespace.
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Log("SKIP-NS", err)
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 60*time.Second))
	defer cancel()
	events, err := Watch(ctx, time.Hour) // the kernel's events, not the interval
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("radvol", dir, "tmpfs", syscall.MS_RDONLY, "size=1m"); err != nil {
		t.Log("SKIP-NS", err)
		return
	}
	next := func(kind EventKind) Event {
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("channel closed")
				}
				if e.Volume.MountPoint == dir && e.Kind == kind {
					return e
				}
			case <-ctx.Done():
				t.Fatalf("no %v event", kind)
			}
		}
	}
	e := next(Added)
	want := Volume{MountPoint: dir, Device: "radvol", Type: "tmpfs", ReadOnly: true, System: true}
	if e.Volume != want {
		t.Errorf("added %+v", e.Volume)
	}
	sp, err := SpaceOf(dir)
	if err != nil || sp.Total != 1<<20 {
		t.Errorf("space %+v %v", sp, err)
	}
	if v, err := Containing(dir); err != nil || v != want {
		t.Errorf("Containing %+v %v", v, err)
	}
	if err := syscall.Mount("", dir, "", syscall.MS_REMOUNT, "size=1m"); err != nil {
		t.Fatal(err)
	}
	if e := next(Changed); e.Volume.ReadOnly {
		t.Errorf("changed %+v", e.Volume)
	}
	if err := syscall.Unmount(dir, 0); err != nil {
		t.Fatal(err)
	}
	next(Removed)
	cancel()
	for range events {
	}
}

// TestVolumeWatchNoFDLeak starts and cancels Watch many times and checks
// that the mountinfo file, epoll and pipe descriptors are all closed.
func TestVolumeWatchNoFDLeak(t *testing.T) {
	count := func() int {
		es, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip(err)
		}
		return len(es)
	}
	before := count()
	for range 50 {
		ctx, cancel := context.WithCancel(context.Background())
		ch, err := Watch(ctx, 0)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
		for range ch { // until Watch closes it
		}
	}
	// The poller's goroutines close their descriptors just after the
	// channel closes; give them a moment.
	deadline := time.Now().Add(5 * time.Second)
	n := count()
	for n > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		n = count()
	}
	if n > before {
		t.Errorf("%d descriptors open before, %d after 50 Watch cycles", before, n)
	}
}

// TestVolumeBtrfsDevice: a btrfs mount's number in mountinfo ("0:55 ...
// - btrfs /dev/loop1") names no block device, so the source's is used.
func TestVolumeBtrfsDevice(t *testing.T) {
	for rdev, want := range map[uint64]string{
		0x0701:   "7:1",
		0x0811:   "8:17",
		0x10300:  "259:0",
		0x100803: "8:259",
		0xfd00:   "253:0",
	} {
		if got := devNumbers(rdev); got != want {
			t.Errorf("devNumbers(%#x) = %q, want %q", rdev, got, want)
		}
	}
	// Not a block device, or not under /dev: the mount's own number.
	for _, source := range []string{"/dev/null", "/dev/radlib-no-such-device", "server:/export", "tmpfs"} {
		if got := blockDevice("0:55", source); got != "0:55" {
			t.Errorf("blockDevice(0:55, %q) = %q", source, got)
		}
	}
	if got := blockDevice("8:1", "/dev/radlib-no-such-device"); got != "8:1" {
		t.Errorf("a real number changed: %q", got)
	}
}
