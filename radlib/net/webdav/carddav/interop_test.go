package carddav

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/webdav"
)

// TestInterop runs the client against a real CardDAV server, such as
// Radicale from internal/interop/dav.py. It creates an address book
// named radgo-interop-<time> in the first home set and deletes it at the
// end.
//
//	CARDDAV_TEST_URL=http://127.0.0.1:5232/ CARDDAV_TEST_USER=me CARDDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav/carddav
func TestInterop(t *testing.T) {
	base := os.Getenv("CARDDAV_TEST_URL")
	if base == "" {
		t.Skip("CARDDAV_TEST_URL not set")
	}
	dav, err := webdav.New(base, &webdav.Options{Username: os.Getenv("CARDDAV_TEST_USER"), Password: os.Getenv("CARDDAV_TEST_PASS")})
	if err != nil {
		t.Fatal(err)
	}
	c := New(dav, &Options{MultigetBatch: 2})
	homes, err := c.HomeSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := homes[0] + fmt.Sprintf("radgo-interop-%d/", time.Now().UnixNano())
	if err := c.CreateAddressBook(ctx, p, &AddressBook{Name: "radgo interop", Description: "made by go test"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Delete(ctx, p, nil) })
	books, err := c.AddressBooks(ctx, homes[0])
	if err != nil {
		t.Fatal(err)
	}
	var mine *AddressBook
	for _, b := range books {
		if b.Path == p {
			mine = b
		}
	}
	if mine == nil || mine.Name != "radgo interop" {
		t.Fatalf("address book not listed as made: %+v", mine)
	}
	t.Logf("address book %+v", *mine)
	start, err := c.Sync(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	people := [][2]string{{"Ann Example", "ann@example.com"}, {"Bob Other", "bob@other.org"}, {"Cyrus Daboo", "cyrus@example.com"}}
	for i, x := range people {
		if _, err := c.Put(ctx, fmt.Sprintf("%s%d.vcf", p, i), card(fmt.Sprint("radgo-c", i), x[0], x[1]), &webdav.Conditions{MustNotExist: true}); err != nil {
			t.Fatal(err)
		}
	}
	// From here, so that what goes was there at the token: a server need
	// not report a member made and removed since.
	full, err := c.Sync(ctx, p, start.Token)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := c.Query(ctx, p, &Query{Props: []PropFilter{{Name: "EMAIL", Matches: []TextMatch{{Text: "@example.com", MatchType: EndsWith}}}}})
	if err != nil || len(objs) != 2 {
		t.Errorf("ends-with: %d %v", len(objs), err)
	}
	objs, err = c.Query(ctx, p, &Query{Test: AllOf, Props: []PropFilter{
		{Name: "EMAIL", Matches: []TextMatch{{Text: "example.com"}}},
		{Name: "FN", Matches: []TextMatch{{Text: "cyrus", MatchType: StartsWith}}},
	}})
	if err != nil || len(objs) != 1 {
		t.Errorf("allof: %d %v", len(objs), err)
	}
	got, err := c.Multiget(ctx, p, []string{p + "0.vcf", p + "1.vcf", p + "2.vcf", p + "missing.vcf"})
	if err != nil || len(got) != 3 {
		t.Errorf("multiget: %d %v", len(got), err)
	}
	o, err := c.Get(ctx, p+"1.vcf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Put(ctx, o.Path, o.Card, &webdav.Conditions{IfMatch: `"stale"`}); !errors.Is(err, webdav.ErrPreconditionFailed) {
		t.Errorf("stale update: %v", err)
	}
	if err := c.Delete(ctx, p+"0.vcf", nil); err != nil {
		t.Errorf("delete: %v", err)
	}
	res, err := c.Sync(ctx, p, full.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 0 || len(res.Removed) != 1 {
		t.Errorf("sync: %d changed, removed %v", len(res.Changed), res.Removed)
	}
}
