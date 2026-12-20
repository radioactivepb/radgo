package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestLive runs against a real Secret Service on the bus named by
// KEYRING_TEST_BUS (for example gnome-keyring-daemon --unlock on a private
// dbus-daemon; see keyring_test.go's comment). With secret-tool on PATH it
// also checks that items written here are read by libsecret and the
// other way round.
func TestLive(t *testing.T) {
	addr := os.Getenv("KEYRING_TEST_BUS")
	if addr == "" {
		t.Skip("set KEYRING_TEST_BUS to a bus with a Secret Service")
	}
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprint("plain=", plain), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(30*time.Second, 120*time.Second))
			defer cancel()
			kr, err := OpenAddr(ctx, addr, &Options{plainOnly: plain})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { kr.Close() }) // runs after the Delete cleanup below
			if kr.Encrypted() == plain {
				t.Fatalf("encrypted = %v", kr.Encrypted())
			}
			svc := fmt.Sprintf("radlib-test-%v-%d", plain, time.Now().UnixNano())
			// Registered before the first Set so a failure part-way leaves
			// nothing behind. It uses its own context: ctx may be done.
			t.Cleanup(func() {
				cctx, ccancel := context.WithTimeout(context.Background(), testutil.ScaleMax(30*time.Second, 120*time.Second))
				defer ccancel()
				if _, err := kr.Delete(cctx, map[string]string{"service": svc}); err != nil {
					t.Errorf("cleanup Delete: %v", err)
				}
			})
			// Every length around the AES block size, and binary content.
			for n := 0; n <= 70; n++ {
				secret := bytes.Repeat([]byte{byte(n), 0, 0xff}, n)[:n]
				attrs := map[string]string{"service": svc, "n": fmt.Sprint(n)}
				if err := kr.Set(ctx, "test", attrs, secret); err != nil {
					t.Fatalf("Set %d: %v", n, err)
				}
				got, err := kr.Get(ctx, attrs)
				if err != nil || !bytes.Equal(got, secret) {
					t.Fatalf("Get %d: %x %v", n, got, err)
				}
			}
			items, err := kr.Search(ctx, map[string]string{"service": svc})
			if err != nil || len(items) != 71 {
				t.Fatalf("Search: %d items, %v", len(items), err)
			}
			if items[0].Label != "test" || items[0].Attributes["service"] != svc || items[0].Created.IsZero() {
				t.Errorf("item: %+v", items[0])
			}
			// Replacing keeps one item.
			if err := kr.SetPassword(ctx, svc, "ada", "one"); err != nil {
				t.Fatal(err)
			}
			if err := kr.SetPassword(ctx, svc, "ada", "two"); err != nil {
				t.Fatal(err)
			}
			if pw, err := kr.GetPassword(ctx, svc, "ada"); err != nil || pw != "two" {
				t.Errorf("GetPassword = %q, %v", pw, err)
			}
			if n, err := kr.Delete(ctx, map[string]string{"service": svc}); err != nil || n != 72 {
				t.Errorf("Delete = %d, %v", n, err)
			}
			if _, err := kr.GetPassword(ctx, svc, "ada"); !errors.Is(err, ErrNotFound) {
				t.Errorf("after delete: %v", err)
			}
			if err := kr.DeletePassword(ctx, svc, "ada"); !errors.Is(err, ErrNotFound) {
				t.Errorf("DeletePassword of nothing: %v", err)
			}

			if _, err := exec.LookPath("secret-tool"); err != nil {
				return
			}
			env := append(os.Environ(), "DBUS_SESSION_BUS_ADDRESS="+addr)
			// libsecret writes, we read.
			cmd := exec.Command("secret-tool", "store", "--label=x", "service", svc, "username", "bob")
			cmd.Env, cmd.Stdin = env, strings.NewReader("from libsecret ü")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("secret-tool store: %v %s", err, out)
			}
			if pw, err := kr.GetPassword(ctx, svc, "bob"); err != nil || pw != "from libsecret ü" {
				t.Errorf("read libsecret's item: %q %v", pw, err)
			}
			// We write, libsecret reads.
			if err := kr.SetPassword(ctx, svc, "carol", "from radlib\x01"); err != nil {
				t.Fatal(err)
			}
			cmd = exec.Command("secret-tool", "lookup", "service", svc, "username", "carol")
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil || string(out) != "from radlib\x01" {
				t.Errorf("secret-tool lookup: %q %v", out, err)
			}
			kr.Delete(ctx, map[string]string{"service": svc})
		})
	}
}
