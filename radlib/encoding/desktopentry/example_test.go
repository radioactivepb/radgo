package desktopentry_test

import (
	"fmt"
	"log"
	"strings"

	"git.radon.win/radon/radlib-go/v2/encoding/desktopentry"
)

// Write a launcher that opens example: links and .ex files.
func ExampleEntry() {
	e := desktopentry.Entry{
		Name:       "Example",
		Icon:       "org.example.App",
		Exec:       desktopentry.QuoteExec([]string{"/opt/Example App/example", "%U"}),
		Categories: []string{"Utility"},
		MimeType:   []string{"x-scheme-handler/example", "application/x-example"},
	}
	fmt.Print(string(e.File().Bytes()))
	// Output:
	// [Desktop Entry]
	// Type=Application
	// Version=1.5
	// Name=Example
	// Icon=org.example.App
	// Exec="/opt/Example App/example" %U
	// Categories=Utility;
	// MimeType=x-scheme-handler/example;application/x-example;
}

// Read a desktop file and build the command that opens a file with it.
func ExampleExpand() {
	f, err := desktopentry.Parse(strings.NewReader("[Desktop Entry]\nName=Viewer\nExec=viewer --fullscreen %f\n"))
	if err != nil {
		log.Fatal(err)
	}
	g := f.Group("Desktop Entry")
	exec, _ := g.Get("Exec")
	args, err := desktopentry.Expand(exec, []string{"/home/me/a.png"}, "", g.Localized("Name", "de_DE"), "")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(args)
	// Output: [viewer --fullscreen /home/me/a.png]
}

// Build an Exec value from a program path that contains a percent sign,
// then add the field code for the URLs to open.
func ExampleQuoteArgs() {
	exec := desktopentry.QuoteArgs([]string{"/opt/50% Off/app", "--new-window"}) + " %U"
	fmt.Println(exec)
	args, _ := desktopentry.Expand(exec, []string{"https://example.com/"}, "", "", "")
	fmt.Printf("%q\n", args)
	// Output:
	// "/opt/50%% Off/app" --new-window %U
	// ["/opt/50% Off/app" "--new-window" "https://example.com/"]
}
