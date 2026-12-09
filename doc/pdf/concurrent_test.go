package pdf

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

// TestReaderConcurrentCold shares one freshly opened Reader (no page tree,
// objects or fonts loaded yet) between goroutines that all start at once,
// so the page list, the object cache and the font cache are filled by
// racing callers. Reader is documented safe for concurrent use. Each
// goroutine must read the same text, content streams and objects as a
// Reader used from one goroutine.
func TestReaderConcurrentCold(t *testing.T) {
	for _, name := range []string{"testdata/text/lo-writer.pdf", "testdata/text/columns.pdf"} {
		t.Run(name, func(t *testing.T) {
			seq, err := OpenFile(name, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer seq.Close()
			wantText, err := seq.Text()
			if err != nil {
				t.Fatal(err)
			}
			var wantContents [][]byte
			for _, p := range seq.Pages() {
				c, err := p.Contents()
				if err != nil {
					t.Fatal(err)
				}
				wantContents = append(wantContents, c)
			}
			nums := seq.Objects()
			wantObj := make([]string, len(nums))
			for i, n := range nums {
				wantObj[i] = objString(seq.Object(Ref{Num: n}))
			}

			r, err := OpenFile(name, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			start := make(chan struct{})
			var wg sync.WaitGroup
			for g := 0; g < 8; g++ {
				wg.Add(1)
				go func(g int) {
					defer wg.Done()
					<-start
					switch g % 4 {
					case 0: // whole-document text: pages, fonts, content
						if got, err := r.Text(); err != nil || got != wantText {
							t.Errorf("goroutine %d: Text differs (err %v)", g, err)
						}
					case 1: // pages from the end, so page loads interleave
						ps := r.Pages()
						if len(ps) != len(wantContents) {
							t.Errorf("goroutine %d: %d pages, want %d", g, len(ps), len(wantContents))
							return
						}
						for i := len(ps) - 1; i >= 0; i-- {
							c, err := ps[i].Contents()
							if err != nil || !bytes.Equal(c, wantContents[i]) {
								t.Errorf("goroutine %d: page %d contents differ (err %v)", g, i, err)
							}
							if _, err := ps[i].Chars(); err != nil {
								t.Errorf("goroutine %d: page %d chars: %v", g, i, err)
							}
						}
					default: // every object, offset per goroutine
						for k := range nums {
							i := (k + g*7) % len(nums)
							if got := objString(r.Object(Ref{Num: nums[i]})); got != wantObj[i] {
								t.Errorf("goroutine %d: object %d differs", g, nums[i])
								return
							}
							if s, ok := r.Object(Ref{Num: nums[i]}).(*Stream); ok {
								if _, err := r.ReadStream(s); err != nil {
									t.Errorf("goroutine %d: stream %d: %v", g, nums[i], err)
								}
							}
						}
					}
				}(g)
			}
			close(start)
			wg.Wait()
		})
	}
}

// objString prints an object for comparison between Readers; a stream
// prints as its dictionary, not its address.
func objString(o Object) string {
	if s, ok := o.(*Stream); ok {
		return "stream " + fmt.Sprint(s.Dict)
	}
	return fmt.Sprint(o)
}
