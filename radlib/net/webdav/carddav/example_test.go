package carddav_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radlib/encoding/vcard"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/carddav"
)

// Find the user's address books from an email address, look up a
// contact and add one. It needs a real account, so it has no output.
func Example() {
	ctx := context.Background()
	c, err := carddav.Discover(ctx, "me@example.com",
		&webdav.Options{Username: "me@example.com", Password: "app-password"}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	homes, err := c.HomeSet(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	books, err := c.AddressBooks(ctx, homes[0])
	if err != nil || len(books) == 0 {
		fmt.Println("no address books", err)
		return
	}
	objs, err := c.Query(ctx, books[0].Path, &carddav.Query{Props: []carddav.PropFilter{{
		Name: "FN", Matches: []carddav.TextMatch{{Text: "ann"}},
	}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, o := range objs {
		if o.Err == nil {
			fmt.Println(o.Card.FormattedName(), o.Card.Text("EMAIL"))
		}
	}

	card := vcard.New("3.0")
	card.AddText("UID", "0c3e2a4e-7f43-4c0e-9d77-2d0c3a1f9b55")
	card.AddText("FN", "Ann Example")
	card.AddText("EMAIL", "ann@example.com")
	_, err = c.Put(ctx, books[0].Path+"0c3e2a4e-7f43-4c0e-9d77-2d0c3a1f9b55.vcf", card,
		&webdav.Conditions{MustNotExist: true})
	fmt.Println(err)
}
