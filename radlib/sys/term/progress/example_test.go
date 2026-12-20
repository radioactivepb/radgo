package progress_test

import (
	"fmt"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term/progress"
)

func Example() {
	d := progress.New(nil) // live on a terminal, plain lines otherwise
	defer d.Close()
	files := []string{"a.txt", "b.txt", "c.txt"}
	all := d.Bar("files", int64(len(files)), nil)
	for _, f := range files {
		b := d.Bar(f, 1<<20, &progress.BarOptions{Unit: progress.Bytes, Remove: true})
		r := b.Reader(strings.NewReader(strings.Repeat("x", 1<<20)))
		buf := make([]byte, 64<<10)
		for {
			if _, err := r.Read(buf); err != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		b.Done()
		fmt.Fprintln(d.Writer(), "copied", f)
		all.Add(1)
	}
	all.Done()
}
