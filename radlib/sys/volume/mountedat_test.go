package volume

import "testing"

func TestMountedAt(t *testing.T) {
	vols := []Volume{{MountPoint: "/", Device: "a"}, {MountPoint: "/x", Device: "b"}, {MountPoint: "/x", Device: "c"}}
	if v, ok := mountedAt(vols, "/x"); !ok || v.Device != "c" {
		t.Errorf("mountedAt(/x) = %+v, %v, want the last mount", v, ok)
	}
	if _, ok := mountedAt(vols, "/x/y"); ok {
		t.Error("mountedAt found a folder that is no mount point")
	}
}
