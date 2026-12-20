package plist_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// Write a minimal Info.plist and read it back.
func Example() {
	type Info struct {
		Name       string `plist:"CFBundleName"`
		Identifier string `plist:"CFBundleIdentifier"`
		Executable string `plist:"CFBundleExecutable"`
		Version    string `plist:"CFBundleShortVersionString,omitempty"`
	}
	b, err := plist.Marshal(Info{Name: "Example", Identifier: "org.example.App", Executable: "example"}, plist.XML)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(b))

	var back Info
	if _, err := plist.Unmarshal(b, &back); err != nil {
		log.Fatal(err)
	}
	fmt.Println(back.Identifier)
	// Output:
	// <?xml version="1.0" encoding="UTF-8"?>
	// <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
	// <plist version="1.0">
	// <dict>
	// 	<key>CFBundleExecutable</key>
	// 	<string>example</string>
	// 	<key>CFBundleIdentifier</key>
	// 	<string>org.example.App</string>
	// 	<key>CFBundleName</key>
	// 	<string>Example</string>
	// </dict>
	// </plist>
	// org.example.App
}

// Read any property list into generic values.
func ExampleUnmarshal() {
	data := []byte(`<plist version="1.0"><dict><key>Count</key><integer>3</integer><key>Tags</key><array><string>a</string></array></dict></plist>`)
	var v any
	format, err := plist.Unmarshal(data, &v)
	if err != nil {
		log.Fatal(err)
	}
	m := v.(map[string]any)
	fmt.Println(format, m["Count"], m["Tags"])
	// Output: xml 3 [a]
}
