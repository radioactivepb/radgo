package volume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const volumeSample = `22 28 0:21 / /sys rw,nosuid,nodev,noexec,relatime shared:7 - sysfs sysfs rw
28 1 8:2 / / rw,relatime shared:1 - ext4 /dev/sda2 rw,errors=remount-ro
40 28 8:17 / /run/media/ann/USB\040STICK rw,nosuid,nodev,relatime shared:90 - vfat /dev/sdb1 rw,fmask=0022
41 28 0:50 / /mnt/nas rw,relatime shared:91 - nfs4 server:/export rw,vers=4.2
42 28 7:3 / /snap/core/1 ro,nodev,relatime shared:92 - squashfs /dev/loop3 ro
43 28 8:3 / /data ro,relatime shared:93 master:4 - xfs /dev/sda3 rw
44 28 0:51 / /tmp rw shared:94 - tmpfs tmpfs rw
45 28 8:4 / /data rw,relatime shared:95 - btrfs /dev/sda4 rw
garbage line
46 28 8:5 / relative rw - ext4 /dev/sda5 rw
`

func TestVolumeParseMountinfo(t *testing.T) {
	es, err := parseMountinfo(strings.NewReader(volumeSample), DefaultMaxTableSize, DefaultMaxMounts)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 8 {
		t.Fatalf("got %d entries: %+v", len(es), es)
	}
	want := mountEntry{dev: "8:17", mountPoint: "/run/media/ann/USB STICK", opts: "rw,nosuid,nodev,relatime",
		fsType: "vfat", source: "/dev/sdb1", superOpts: "rw,fmask=0022"}
	if es[2] != want {
		t.Errorf("entry 2 = %+v", es[2])
	}
	vols := volumesFromMountinfo(es,
		func(src string) string {
			if src == "/dev/sdb1" {
				return "USB STICK"
			}
			return ""
		},
		func(dev string) bool { return dev == "8:17" })
	got := map[string]Volume{}
	var order []string
	for _, v := range vols {
		got[v.MountPoint] = v
		order = append(order, v.MountPoint)
	}
	wantOrder := []string{"/sys", "/", "/run/media/ann/USB STICK", "/mnt/nas", "/snap/core/1", "/tmp", "/data"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Errorf("order %q", order)
	}
	checks := map[string]Volume{
		"/sys":                     {MountPoint: "/sys", Device: "sysfs", Type: "sysfs", System: true},
		"/":                        {MountPoint: "/", Device: "/dev/sda2", Type: "ext4"},
		"/run/media/ann/USB STICK": {MountPoint: "/run/media/ann/USB STICK", Device: "/dev/sdb1", Type: "vfat", Label: "USB STICK", Removable: true},
		"/mnt/nas":                 {MountPoint: "/mnt/nas", Device: "server:/export", Type: "nfs4", Network: true},
		"/snap/core/1":             {MountPoint: "/snap/core/1", Device: "/dev/loop3", Type: "squashfs", ReadOnly: true, System: true},
		"/tmp":                     {MountPoint: "/tmp", Device: "tmpfs", Type: "tmpfs", System: true},
		// The later mount on /data hides the read-only one.
		"/data": {MountPoint: "/data", Device: "/dev/sda4", Type: "btrfs"},
	}
	for mp, w := range checks {
		if got[mp] != w {
			t.Errorf("%s:\n got %+v\nwant %+v", mp, got[mp], w)
		}
	}
}

func TestVolumeParseMountinfoLimits(t *testing.T) {
	line := "28 1 8:2 / / rw - ext4 /dev/sda2 rw\n"
	in := strings.Repeat(line, 10)
	if _, err := parseMountinfo(strings.NewReader(in), int64(len(in)), 10); err != nil {
		t.Fatalf("at the limits: %v", err)
	}
	if _, err := parseMountinfo(strings.NewReader(in), int64(len(in)), 9); !errors.Is(err, ErrTooLarge) {
		t.Errorf("count: %v", err)
	}
	if _, err := parseMountinfo(strings.NewReader(in), int64(len(in))-1, 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("size: %v", err)
	}
	long := "1 1 8:2 / /" + strings.Repeat("a", maxMountinfoLine) + " rw - ext4 x rw\n"
	if _, err := parseMountinfo(strings.NewReader(long), DefaultMaxTableSize, 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("line: %v", err)
	}
}

func TestVolumeUnescape(t *testing.T) {
	for in, want := range map[string]string{
		`a\040b`:        "a b",
		`tab\011nl\012`: "tab\tnl\n",
		`back\134slash`: `back\slash`,
		`bad\08`:        `bad\08`,
		`short\04`:      `short\04`,
		`high\777`:      `high\777`,
		`end\`:          `end\`,
	} {
		if got := unescapeOctal(in); got != want {
			t.Errorf("unescapeOctal(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`My\x20Disk`:  "My Disk",
		`a\x2fb`:      "a/b",
		`bad\xzz`:     `bad\xzz`,
		`short\x2`:    `short\x2`,
		`caps\x2F`:    "caps/",
		`plain-label`: "plain-label",
	} {
		if got := unescapeUdev(in); got != want {
			t.Errorf("unescapeUdev(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVolumeHasOpt(t *testing.T) {
	if !hasOpt("rw,ro", "ro") || hasOpt("rw,errors=remount-ro", "ro") || hasOpt("", "ro") {
		t.Fatal("hasOpt")
	}
}

func TestVolumeDiff(t *testing.T) {
	a := Volume{MountPoint: "/a", Device: "/dev/a"}
	b := Volume{MountPoint: "/b", Device: "/dev/b"}
	c := Volume{MountPoint: "/c", Device: "/dev/c"}
	b2 := b
	b2.ReadOnly = true
	got := diff([]Volume{a, b}, []Volume{c, b2})
	want := []Event{{Removed, a}, {Changed, b2}, {Added, c}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %+v", got)
	}
	if d := diff([]Volume{a, b}, []Volume{b, a}); len(d) != 0 {
		t.Fatalf("reordered: %+v", d)
	}
}

func TestVolumeContaining(t *testing.T) {
	vols := []Volume{{MountPoint: "/"}, {MountPoint: "/home"}, {MountPoint: "/home/ann/nas"}, {MountPoint: "/ho"}}
	for p, want := range map[string]string{
		"/":               "/",
		"/etc/passwd":     "/",
		"/home":           "/home",
		"/home/ann/x":     "/home",
		"/home/ann/nas":   "/home/ann/nas",
		"/home/ann/nas/f": "/home/ann/nas",
		"/home/ann/nasty": "/home",
		"/hom":            "/",
	} {
		v, ok := containing(vols, p, false)
		if !ok || v.MountPoint != want {
			t.Errorf("containing(%q) = %q, %v; want %q", p, v.MountPoint, ok, want)
		}
	}
	win := []Volume{{MountPoint: `C:\`}, {MountPoint: `D:\`}}
	if v, ok := containing(win, `d:\Music\a.mp3`, true); !ok || v.MountPoint != `D:\` {
		t.Errorf("windows: %q %v", v.MountPoint, ok)
	}
	if _, ok := containing(win, `E:\x`, true); ok {
		t.Error("E: found")
	}
}

func TestVolumeWatchLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trig := make(chan struct{}, 1)
	ch := make(chan Event, 16)
	a := Volume{MountPoint: "/a"}
	b := Volume{MountPoint: "/b"}
	lists := [][]Volume{{a, b}, nil, {b}}
	errs := []error{nil, errors.New("read failed"), nil}
	i := 0
	read := func() ([]Volume, error) {
		l, e := lists[i], errs[i]
		i++
		return l, e
	}
	done := make(chan struct{})
	go func() { watchLoop(ctx, []Volume{a}, trig, read, ch); close(done) }()
	next := func() Event {
		select {
		case e := <-ch:
			return e
		case <-time.After(10 * time.Second):
			t.Fatal("no event")
		}
		return Event{}
	}
	trig <- struct{}{}
	if e := next(); e != (Event{Added, b}) {
		t.Fatalf("first: %+v", e)
	}
	trig <- struct{}{} // read fails: nothing
	trig <- struct{}{}
	if e := next(); e != (Event{Removed, a}) {
		t.Fatalf("second: %+v", e)
	}
	cancel()
	<-done
	if Added.String() != "added" || Removed.String() != "removed" || Changed.String() != "changed" || EventKind(9).String() != "unknown" {
		t.Error("EventKind.String")
	}
}

func TestVolumeTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ch, stop := tick(ctx, 10*time.Millisecond)
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("no tick")
	}
	cancel()
	for range ch {
	}
	_, stop2 := tick(context.Background(), time.Hour)
	stop2()
	stop()
}

func TestVolumeOptions(t *testing.T) {
	if options(nil) != (Options{}) || options(&Options{Force: true}) != (Options{Force: true}) {
		t.Fatal("options")
	}
}

func FuzzVolumeMountinfo(f *testing.F) {
	f.Add([]byte(volumeSample))
	f.Add([]byte("1 2 3:4 / /a\\040b rw - x y z\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		es, err := parseMountinfo(strings.NewReader(string(b)), 1<<20, 1000)
		if err != nil {
			return
		}
		for _, e := range es {
			if e.mountPoint == "" || e.mountPoint[0] != '/' {
				t.Fatalf("bad mount point %q", e.mountPoint)
			}
		}
		vols := volumesFromMountinfo(es, func(string) string { return "" }, func(string) bool { return false })
		seen := map[string]bool{}
		for _, v := range vols {
			if seen[v.MountPoint] {
				t.Fatalf("mount point %q twice", v.MountPoint)
			}
			seen[v.MountPoint] = true
		}
		unescapeUdev(string(b))
	})
}

// SpaceOf takes a file as well as a folder.
func TestSpaceOfFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp, err := SpaceOf(file)
	if errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil || sp.Total == 0 || sp.Free > sp.Total || sp.Available > sp.Total {
		t.Errorf("SpaceOf(file) = %+v, %v", sp, err)
	}
}
