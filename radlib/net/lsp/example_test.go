package lsp_test

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/sys/shellenv"
)

// Starting gopls for a module and stopping it again. shellenv.LookPath
// finds gopls also when the program was started from the macOS Dock,
// which gives it no shell PATH.
func ExampleStart() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	path, err := shellenv.LookPath(ctx, "gopls")
	if err != nil {
		log.Fatal(err)
	}
	c, err := lsp.Start(ctx, exec.Command(path), &lsp.Options{
		ClientName: "example",
		RootURI:    lsp.FileURI("."),
		OnDiagnostics: func(uri lsp.URI, version int32, ok bool, diags []lsp.Diagnostic) {
			for _, d := range diags {
				fmt.Println(uri, d.Range.Start.Line+1, d.Message)
			}
		},
		OnMessage: func(m lsp.Message) { log.Print(m.Message) },
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Shutdown(context.Background())
	fmt.Println(c.Server().Name, c.Capabilities().Hover)
}
