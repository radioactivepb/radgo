package sqlite_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"git.radon.win/radon/radlib-go/v2/encoding/sqlite"
)

func ExampleOpen() {
	// Open takes any io.ReaderAt, here the bytes of a file already in memory.
	data, err := os.ReadFile("testdata/example.db")
	if err != nil {
		panic(err)
	}
	db, err := sqlite.Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	fmt.Println(db.Tables())

	// Input that is not a SQLite file is reported as ErrFormat.
	text := strings.Repeat("plain text, not a database. ", 8)
	_, err = sqlite.Open(strings.NewReader(text), int64(len(text)), nil)
	fmt.Println(errors.Is(err, sqlite.ErrFormat))
	// Output:
	// [notes]
	// true
}
