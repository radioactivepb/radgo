package fts

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// ReadFrom must drop the sorted-term cache before it releases the lock,
// or a concurrent prefix/fuzzy Search pairs old terms with the new map
// and panics (#265).
func TestReadFromConcurrentSearch(t *testing.T) {
	mk := func(prefix string) []byte {
		ix := New(nil)
		for i := 0; i < 50; i++ {
			ix.Add(fmt.Sprint(i), Field{"body", fmt.Sprintf("%sword%d", prefix, i)})
		}
		var b bytes.Buffer
		ix.WriteTo(&b)
		return b.Bytes()
	}
	a, b := mk("alpha"), mk("beta")
	ix := New(nil)
	if _, err := ix.ReadFrom(bytes.NewReader(a)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := ParseQuery("alpha* OR beta* OR alphaw~1")
			for {
				select {
				case <-stop:
					return
				default:
					ix.Search(q, nil)
				}
			}
		}()
	}
	defer func() { close(stop); wg.Wait() }()
	rounds := 20000
	if testutil.RaceEnabled {
		rounds = 2000
	}
	for i := 0; i < rounds; i++ {
		src := a
		if i%2 == 1 {
			src = b
		}
		ix.ReadFrom(bytes.NewReader(src))
	}
}
