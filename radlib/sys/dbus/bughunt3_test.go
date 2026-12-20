package dbus

import (
	"context"
	"testing"
)

// RequestName and NameHasOwner return an error, not panic, on a reply with
// no value or a value of the wrong type (#240).
func TestNameCallsBadReply(t *testing.T) {
	for _, name := range []string{"RequestName", "NameHasOwner"} {
		for _, sig := range []string{"", "s"} {
			t.Run(name+"/"+sig, func(t *testing.T) {
				cli, peer := pipeClient(t)
				go func() {
					m, err := peer.Read()
					if err != nil {
						return
					}
					peer.send(MethodReturn, 1, func(field func(byte, string, any)) {
						field(5, "u", m.Serial)
						field(7, "s", "org.freedesktop.DBus")
					}, sig, func(b *Msg) {
						if sig != "" {
							b.Str("x")
						}
					})
				}()
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("panicked: %v", r)
					}
				}()
				var err error
				if name == "RequestName" {
					_, err = cli.RequestName(context.Background(), "a.b", 0)
				} else {
					_, err = cli.NameHasOwner(context.Background(), "a.b")
				}
				if err == nil {
					t.Error("no error for a bad reply")
				}
			})
		}
	}
}
