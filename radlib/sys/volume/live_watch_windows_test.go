package volume_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/volume"
)

// Watch sees a drive letter come and go: one made with subst, which needs
// no rights and no drive.
func TestLiveVolumeWatch(t *testing.T) {
	liveGate(t)
	vols, err := volume.List()
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, v := range vols {
		used[v.MountPoint] = true
	}
	drive := ""
	for c := 'Z'; c > 'F'; c-- {
		if !used[string(c)+`:\`] && exec.Command("subst", string(c)+":", t.TempDir()).Run() == nil {
			drive = string(c) + ":"
			break
		}
	}
	if drive == "" {
		t.Skip("no free drive letter")
	}
	defer exec.Command("subst", drive, "/D").Run()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events, err := volume.Watch(ctx, 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("subst", drive, "/D").CombinedOutput(); err != nil {
		t.Fatalf("subst /D: %v %s", err, out)
	}
	want := func(k volume.EventKind) {
		t.Helper()
		for ev := range events {
			t.Logf("%v %+v", ev.Kind, ev.Volume)
			if ev.Volume.MountPoint == drive+`\` {
				if ev.Kind != k {
					t.Errorf("got %v, want %v", ev.Kind, k)
				}
				return
			}
		}
		t.Fatalf("no %v event for %s", k, drive)
	}
	want(volume.Removed)
	if out, err := exec.Command("subst", drive, t.TempDir()).CombinedOutput(); err != nil {
		t.Fatalf("subst: %v %s", err, out)
	}
	want(volume.Added)
}
