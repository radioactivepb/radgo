package ssh

import (
	"net"
	"testing"
)

// TestNewClientNilConfig: a nil config or a missing HostKeyCallback is an
// error before any I/O, not a panic (api-review/radlib.md).
func TestNewClientNilConfig(t *testing.T) {
	for _, cfg := range []*ClientConfig{nil, {User: "u"}} {
		a, b := net.Pipe()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("config %+v: panic %v", cfg, r)
				}
			}()
			if c, err := NewClient(a, "h", cfg); err == nil || c != nil {
				t.Errorf("config %+v: %v, %v", cfg, c, err)
			}
		}()
		a.Close()
		b.Close()
	}
}
