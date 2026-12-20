package toml_test

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/v2/encoding/toml"
)

type Config struct {
	Title   string
	Timeout time.Duration
	Owner   struct {
		Name string
		DOB  time.Time
	}
	Servers []struct {
		Host string
		Port int
	} `toml:"server"`
}

func Example() {
	doc := `
title = "TOML example"
timeout = "1m30s"

[owner]
name = "Tom"
dob = 1979-05-27T07:32:00-08:00

[[server]]
host = "alpha"
port = 8001

[[server]]
host = "beta"
port = 8002
`
	var c Config
	if err := toml.Unmarshal([]byte(doc), &c); err != nil {
		panic(err)
	}
	fmt.Println(c.Title, c.Timeout, c.Owner.Name, c.Owner.DOB.Year(), len(c.Servers), c.Servers[1].Host)
	// Output: TOML example 1m30s Tom 1979 2 beta
}

func ExampleMarshal() {
	v := struct {
		Name  string   `toml:"name"`
		Tags  []string `toml:"tags"`
		Owner struct {
			Email string `toml:"email"`
		} `toml:"owner"`
	}{Name: "radlib", Tags: []string{"go", "toml"}}
	v.Owner.Email = "dev@example.org"
	b, err := toml.Marshal(v)
	if err != nil {
		panic(err)
	}
	fmt.Print(string(b))
	// Output:
	// name = "radlib"
	// tags = ["go", "toml"]
	//
	// [owner]
	// email = "dev@example.org"
}

// Report keys that match no field, keep the rest, and check which keys
// the file set.
func ExampleDecoder_DecodeMetadata() {
	doc := `
title = "app"

[colors]
foreground = "#ffffff"
backgrond = "#000000"

[[server]]
host = "alpha"
prot = 8001
`
	var c struct {
		Title  string
		Colors struct {
			Foreground string
			Background string
		}
		Servers []struct {
			Host string
			Port int
		} `toml:"server"`
	}
	md, err := toml.NewDecoder(strings.NewReader(doc)).DecodeMetadata(&c)
	if err != nil {
		panic(err)
	}
	for _, k := range md.Undecoded() {
		fmt.Printf("line %d: unknown key %s\n", k.Line, k)
	}
	fmt.Println(c.Title, c.Servers[0].Host)
	fmt.Println(md.IsDefined("colors", "foreground"), md.IsDefined("colors", "cursor"))
	// Output:
	// line 6: unknown key colors.backgrond
	// line 10: unknown key server.prot
	// app alpha
	// true false
}

func ExampleDecodeError() {
	err := toml.Unmarshal([]byte("[[server]]\nhost = \"alpha\"\nport = \"80\""), new(Config))
	var de *toml.DecodeError
	if errors.As(err, &de) {
		fmt.Println(de.Key, de.Line, de.Column)
		fmt.Println(err)
	}
	// Output:
	// server.0.port 3 8
	// toml: line 3, column 8: server.0.port: cannot decode string into Go value of type int
}
