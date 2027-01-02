package webdav

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestInterop runs the client against a real WebDAV server, such as
// WsgiDAV from internal/interop/dav.py. It works in a scratch collection
// named radgo-interop-<time> and removes it at the end.
//
//	WEBDAV_TEST_URL=http://127.0.0.1:8080/ WEBDAV_TEST_USER=me WEBDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav
func TestInterop(t *testing.T) {
	base := os.Getenv("WEBDAV_TEST_URL")
	if base == "" {
		t.Skip("WEBDAV_TEST_URL not set")
	}
	c, err := New(base, &Options{Username: os.Getenv("WEBDAV_TEST_USER"), Password: os.Getenv("WEBDAV_TEST_PASS")})
	if err != nil {
		t.Fatal(err)
	}
	dir := fmt.Sprintf("radgo-interop-%d/", time.Now().UnixNano())
	if err := c.Mkdir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Delete(ctx, dir, nil) })
	if err := c.Mkdir(ctx, dir); !errors.Is(err, ErrExists) {
		t.Errorf("second Mkdir: %v", err)
	}
	if err := c.Mkdir(ctx, dir+"no/such/"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Mkdir without parent: %v", err)
	}
	name := dir + "a b#1.txt"
	etag, err := c.Put(ctx, name, strings.NewReader("hello, world"), &PutOptions{ContentType: "text/plain", Cond: Conditions{MustNotExist: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Put(ctx, name, strings.NewReader("x"), &PutOptions{Cond: Conditions{MustNotExist: true}}); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("create over existing: %v", err)
	}
	r, err := c.Stat(ctx, name)
	if err != nil || r.Size != 12 || r.Collection {
		t.Fatalf("Stat %+v %v", r, err)
	}
	if etag == "" {
		etag = r.ETag
	}
	if _, err := c.Put(ctx, name, strings.NewReader("x"), &PutOptions{Cond: Conditions{IfMatch: `"stale"`}}); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("stale If-Match: %v", err)
	}
	rc, res, err := c.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "hello, world" || res.ETag == "" {
		t.Errorf("Get %q %+v", b, res)
	}
	if rc, err := c.GetRange(ctx, name, 7, 5, res.ETag); err != nil {
		t.Errorf("GetRange: %v", err)
	} else {
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != "world" {
			t.Errorf("GetRange %q", b)
		}
	}
	list, err := c.List(ctx, dir)
	if err != nil || len(list) != 1 || !strings.HasSuffix(list[0].Path, "/a b#1.txt") {
		t.Fatalf("List %v %v", list, err)
	}
	dead := xml.Name{Space: "urn:radgo:test", Local: "color"}
	if err := c.PropPatch(ctx, name, []Prop{TextProp(dead, "blue & green")}, nil, nil); err != nil {
		t.Errorf("PropPatch: %v", err)
	} else if rs, err := c.PropFind(ctx, name, Depth0, []xml.Name{dead}); err != nil || rs[0].Prop(dead).Text() != "blue & green" {
		t.Errorf("dead property: %v %v", rs, err)
	}
	if err := c.Copy(ctx, name, dir+"copy.txt", nil); err != nil {
		t.Errorf("Copy: %v", err)
	}
	if err := c.Move(ctx, dir+"copy.txt", dir+"moved.txt", &CopyOptions{NoOverwrite: true}); err != nil {
		t.Errorf("Move: %v", err)
	}
	if err := c.Move(ctx, dir+"moved.txt", name, &CopyOptions{NoOverwrite: true}); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("Move without overwrite: %v", err)
	}

	l, err := c.Lock(ctx, name, &LockOptions{Owner: "radgo interop", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Put(ctx, name, strings.NewReader("locked"), nil); !errors.Is(err, ErrLocked) {
		t.Errorf("write without token: %v", err)
	}
	if _, err := c.Put(ctx, name, strings.NewReader("hello, again"), &PutOptions{Cond: Conditions{LockToken: l.Token}}); err != nil {
		t.Errorf("write with token: %v", err)
	}
	if err := c.RefreshLock(ctx, l); err != nil {
		t.Errorf("RefreshLock: %v", err)
	}
	if err := c.Unlock(ctx, l); err != nil {
		t.Errorf("Unlock: %v", err)
	}

	c.Mkdir(ctx, dir+"sub/")
	c.Put(ctx, dir+"sub/z.bin", bytes.NewReader(bytes.Repeat([]byte{1, 2, 3}, 5000)), nil)
	fsys := c.FS(dir)
	defer fsys.Close()
	if err := fstest.TestFS(fsys, "a b#1.txt", "moved.txt", "sub/z.bin"); err != nil {
		t.Errorf("fstest: %v", err)
	}
	if used, avail, err := c.Quota(ctx, dir); err != nil {
		t.Errorf("Quota: %v", err)
	} else {
		t.Logf("quota used %d available %d", used, avail)
	}
	if res, err := c.Sync(ctx, dir, "", nil); err != nil {
		t.Logf("Sync: %v (fine if the server has no sync-collection)", err)
	} else {
		t.Logf("Sync: %d changed, token %q", len(res.Changed), res.Token)
	}
	if err := c.Delete(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stat(ctx, dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after Delete: %v", err)
	}
}
