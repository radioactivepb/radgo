package textenc

import (
	"sync"
	"testing"
)

// resetIndexes drops the lazily built index tables (pointer to code
// point, the reverse maps and the gb18030 ranges) so the next use builds
// them again. Tests only; no other goroutine may be using the package.
func resetIndexes() {
	indexMu.Lock()
	indexes = map[string]*index{}
	indexMu.Unlock()
	rangesOnce = sync.Once{}
	ranges = nil
}

// TestConcurrentEncodings uses every encoding from goroutines that start
// together while the index tables are still unbuilt, so the first decode
// (index load) and the first encode (reverse map) of each table race.
// Encodings are package-level values shared by every caller. Results
// must equal a sequential run.
func TestConcurrentEncodings(t *testing.T) {
	const text = "Grüße, naïve café 1€ — 日本語のテキスト ｶﾀｶﾅ 中文字符 𠀀 한국어 繁體中文 ¥ ½ \u00a0 \U0001F600"
	encs := All()
	type result struct {
		enc []byte
		dec string
	}
	run := func(e *Encoding) (result, bool) {
		if e.newEnc == nil { // replacement: decode only
			return result{dec: e.DecodeString([]byte(text))}, true
		}
		b, err := e.EncodeFile(nil, text, HTML)
		if err != nil {
			return result{}, false
		}
		return result{enc: b, dec: e.DecodeString(b)}, true
	}
	want := make([]result, len(encs))
	for i, e := range encs {
		r, ok := run(e)
		if !ok {
			t.Fatalf("%s: encode failed", e.Name())
		}
		want[i] = r
	}
	resetIndexes()
	defer resetIndexes()

	start := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			for k := range encs {
				i := (k + g*5) % len(encs) // each goroutine in its own order
				got, ok := run(encs[i])
				if !ok || string(got.enc) != string(want[i].enc) || got.dec != want[i].dec {
					t.Errorf("goroutine %d: %s differs", g, encs[i].Name())
				}
			}
		}(g)
	}
	close(start)
	wg.Wait()
}
