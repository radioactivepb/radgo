package ini_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/encoding/ini"
)

const conf = `; global keys come before any section
name = demo

[server]
host = example.org
port = 8080

[paths]
include = a.conf
include = b.conf
`

// Unmarshal fills a struct: a nested struct is a section, a slice
// collects repeated keys.
func Example() {
	var c struct {
		Name   string
		Server struct {
			Host string
			Port int
		}
		Paths struct {
			Include []string
		}
	}
	if err := ini.Unmarshal([]byte(conf), &c); err != nil {
		panic(err)
	}
	fmt.Println(c.Name, c.Server.Host, c.Server.Port, c.Paths.Include)
	// Output: demo example.org 8080 [a.conf b.conf]
}

// Parse keeps the file's order and line numbers, for tools that inspect
// or check a file.
func ExampleParse() {
	f, err := ini.Parse([]byte(conf), ini.Options{Strict: false})
	if err != nil {
		panic(err)
	}
	s := f.Section("server")
	port, _ := s.Get("port")
	fmt.Println(s.Line, port, f.Section("paths").All("include"))
	// Output: 4 8080 [a.conf b.conf]
}
