package demux_test

import (
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media/demux"
)

func ExampleOpen() {
	file, err := os.Open("../matroska/testdata/chapters.mkv")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer file.Close()
	f, err := demux.Open(file)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(f.Format(), f.Title())
	for _, c := range f.Chapters() {
		fmt.Println(c.Start, c.Title)
	}
	packets := 0
	for {
		if _, err := f.ReadPacket(); err == io.EOF {
			break
		} else if err != nil {
			fmt.Println(err)
			return
		}
		packets++
	}
	fmt.Println(packets > 0)
	// Output:
	// matroska Movie Title
	// 0s Intro
	// 400ms Główny
	// true
}
