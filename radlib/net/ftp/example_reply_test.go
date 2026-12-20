package ftp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/ftp"
)

// Tell a missing file (550) from a transient failure (4xx) in a reply error.
func ExampleReplyError() {
	var err error = &ftp.ReplyError{Command: "RETR", Code: 550, Text: "No such file"}
	var re *ftp.ReplyError
	if errors.As(err, &re) {
		fmt.Println(re.Command, re.Code, "temporary:", re.Temporary())
	}
	err = &ftp.ReplyError{Command: "STOR", Code: 452, Text: "Insufficient storage"}
	if errors.As(err, &re) {
		fmt.Println(re.Command, re.Code, "temporary:", re.Temporary())
	}
	// Output:
	// RETR 550 temporary: false
	// STOR 452 temporary: true
}

// Upload a file, then check its size and rename it into place.
func ExampleConn_Store() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := ftp.Dial(ctx, "ftp.example.com:21", &ftp.Options{User: "alice", Password: "s3cret", TLS: ftp.ExplicitTLS})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	if err := c.Store(ctx, "incoming/report.csv.part", strings.NewReader("a,b\n1,2\n")); err != nil {
		log.Fatal(err)
	}
	n, err := c.Size(ctx, "incoming/report.csv.part")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("uploaded", n, "bytes")
	if err := c.Rename(ctx, "incoming/report.csv.part", "incoming/report.csv"); err != nil {
		log.Fatal(err)
	}
}

// Log the commands (passwords are masked) and resume a download.
func ExampleOptions() {
	ctx := context.Background()
	c, err := ftp.Dial(ctx, "ftp.example.com", &ftp.Options{
		OnCommand: func(line string) { log.Println(">", line) },
		OnReply:   func(line string) { log.Println("<", line) },
	}) // anonymous login, plain FTP, passive mode
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	r, err := c.Retrieve(ctx, "pub/big.iso", 1<<20) // continue from byte 1 MiB
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	buf.ReadFrom(r)
	r.Close()
}
