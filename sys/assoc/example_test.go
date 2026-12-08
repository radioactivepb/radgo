package assoc_test

import (
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radlib-go/sys/assoc"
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
	if ok, _ := assoc.IsDefault(app, types); !ok {
		if err := assoc.Register(app, types); err != nil {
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
