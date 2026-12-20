package ftp_test

import (
	"context"
	"io"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/net/ftp"
)

// Download a file over FTPS (explicit TLS) and list a directory.
func Example() {
	ctx := context.Background()
	c, err := ftp.Dial(ctx, "ftp.example.com", &ftp.Options{
		User: "alice", Password: "s3cret", TLS: ftp.ExplicitTLS,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	r, err := c.Retrieve(ctx, "pub/notes.txt", 0)
	if err != nil {
		log.Fatal(err)
	}
	_, err = io.Copy(os.Stdout, r)
	if cerr := r.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		log.Fatal(err)
	}

	names, err := c.NameList(ctx, "pub")
	if err != nil {
		log.Fatal(err)
	}
	for _, n := range names {
		log.Println(n)
	}
	if err := c.Quit(ctx); err != nil {
		log.Fatal(err)
	}
}
