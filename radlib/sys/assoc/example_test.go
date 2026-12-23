package assoc_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// Become the handler of example:// links and .ex files, then handle the
// ones the program was started with.
func Example() {
	app := assoc.App{ID: "org.example.App", Name: "Example"}
	types := assoc.Types{
		Schemes: []string{"example"},
		Files: []assoc.FileType{{
			MIME:        "application/x-example",
			Patterns:    []string{"*.ex"},
			Description: "Example document",
			UTI:         "org.example.document",
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if ok, _ := assoc.IsDefault(app, types); !ok {
		if err := assoc.RegisterContext(ctx, app, types); err != nil {
			log.Print(err)
		}
	}
	dir, _ := os.Getwd()
	urls, files := assoc.Targets(os.Args[1:], dir)
	for _, u := range urls {
		fmt.Println("open link", u.Host, u.Path)
	}
	for _, f := range files {
		fmt.Println("open file", f)
	}
}

// On Windows only the user can choose the default handler: after
// registering, send them to the settings page when the program is not
// the default yet.
func ExampleShowDefaultAppsSettings() {
	app := assoc.App{ID: "org.example.App", Name: "Example"}
	types := assoc.Types{Schemes: []string{"example"}}
	ctx := context.Background()
	if err := assoc.RegisterContext(ctx, app, types); err != nil {
		log.Print(err)
		return
	}
	if ok, _ := assoc.IsDefault(app, types); !ok {
		if err := assoc.ShowDefaultAppsSettings(ctx); err != nil && !errors.Is(err, assoc.ErrUnsupported) {
			log.Print(err)
		}
	}
}
