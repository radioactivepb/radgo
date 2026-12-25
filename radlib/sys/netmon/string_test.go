package netmon

import "testing"

func TestConnectivityStringOutOfRange(t *testing.T) {
	for c, want := range map[Connectivity]string{-1: "Connectivity(-1)", Full: "full", 6: "Connectivity(6)"} {
		if got := c.String(); got != want {
			t.Errorf("Connectivity(%d).String() = %q, want %q", int(c), got, want)
		}
	}
}
