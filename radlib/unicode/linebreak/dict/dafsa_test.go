package dict

import (
	"io/fs"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"
)

// list reads a bundled word list as code point strings.
func list(t testing.TB, s *script) (header, []string) {
	t.Helper()
	gz, err := data.ReadFile("data/" + s.file)
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	h, err := readList(gz, func(w []byte) {
		rs := make([]rune, len(w))
		for i, b := range w {
			switch b {
			case 0xFE:
				rs[i] = 0x200C
			case 0xFF:
				rs[i] = 0x200D
			default:
				rs[i] = s.base + rune(b)
			}
		}
		words = append(words, string(rs))
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, words
}

func TestLists(t *testing.T) {
	want := map[string]int{"Thai": 26383, "Laoo": 30550, "Khmr": 81028, "Mymr": 41120}
	for _, s := range scripts {
		h, words := list(t, s)
		if h.base != s.base || h.count != want[s.code] || len(words) != h.count || h.tag != "release-78.3" {
			t.Errorf("%s: header %+v, %d words", s.file, h, len(words))
		}
		d := s.load()
		if d.words != h.count {
			t.Errorf("%s: built %d words", s.code, d.words)
		}
		for i, w := range words {
			if !Default().Contains(w) {
				t.Fatalf("%s: word %d %q not found", s.code, i, w)
			}
		}
	}
	if got := Scripts(); !slices.IsSorted(got) || len(got) != len(scripts) {
		t.Errorf("Scripts() = %v", got)
	}
}

// TestNonWords checks Contains against the word set on strings that are
// not words: prefixes, words with a rune added or removed, and random
// strings over the script's alphabet.
func TestNonWords(t *testing.T) {
	r := rand.New(rand.NewPCG(10, 0))
	for _, s := range scripts {
		_, words := list(t, s)
		set := make(map[string]bool, len(words))
		var alphabet []rune
		seen := map[rune]bool{}
		for _, w := range words {
			set[w] = true
			for _, c := range w {
				if !seen[c] {
					seen[c] = true
					alphabet = append(alphabet, c)
				}
			}
		}
		check := func(w string) {
			if got := Default().Contains(w); got != set[w] {
				t.Fatalf("%s: Contains(%q) = %v, want %v", s.code, w, got, set[w])
			}
		}
		for range 20000 {
			w := []rune(words[r.IntN(len(words))])
			check(string(w[:r.IntN(len(w)+1)]))
			check(string(append(slices.Clone(w), alphabet[r.IntN(len(alphabet))])))
			i := r.IntN(len(w))
			check(string(append(slices.Clone(w[:i]), w[i+1:]...)))
			rs := make([]rune, 1+r.IntN(8))
			for j := range rs {
				rs[j] = alphabet[r.IntN(len(alphabet))]
			}
			check(string(rs))
		}
	}
	for _, w := range []string{"", "a", "กa", "ภาษา\u0E80", "\u0E00"} {
		if Default().Contains(w) {
			t.Errorf("Contains(%q) = true", w)
		}
	}
	if !Default().Contains("ภาษา") || !Default().Contains("ພາສາ") {
		t.Error("Contains misses common words")
	}
}

// TestMatches compares matches with a plain reading of ICU's
// BytesDictionaryMatcher::matches over the word set.
func TestMatches(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 0))
	for _, s := range scripts {
		_, words := list(t, s)
		set := map[string]bool{}
		prefixes := map[string]bool{} // strings that start a longer word
		for _, w := range words {
			set[w] = true
			rs := []rune(w)
			for i := 1; i < len(rs); i++ {
				prefixes[string(rs[:i])] = true
			}
		}
		d := s.load()
		var lengths [20]int
		for range 5000 {
			// Two or three words glued, plus some noise.
			var run []rune
			for range 1 + r.IntN(3) {
				run = append(run, []rune(words[r.IntN(len(words))])...)
			}
			if r.IntN(3) == 0 {
				run = append(run[:r.IntN(len(run))], []rune(words[r.IntN(len(words))])...)
			}
			n := 1 + r.IntN(len(run))
			run = run[:n]
			count, read := d.matches(run, lengths[:])
			// The reference.
			var want []int
			wantRead := 0
			for i := range run {
				wantRead = i + 1
				p := string(run[:i+1])
				if !set[p] && !prefixes[p] {
					break
				}
				if set[p] && len(want) < 20 {
					want = append(want, i+1)
				}
				if !prefixes[p] {
					break // FINAL_VALUE: no longer word
				}
			}
			if !slices.Equal(lengths[:count], want) || read != wantRead {
				t.Fatalf("%s: matches(%q) = %v, %d; want %v, %d", s.code, string(run), lengths[:count], read, want, wantRead)
			}
		}
	}
}

func TestDataSize(t *testing.T) {
	total := 0
	err := fs.WalkDir(data, "data", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := data.ReadFile(path)
		total += len(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if total > 600<<10 {
		t.Errorf("embedded data is %d bytes, budget 600 KB", total)
	}
}

// TestBuildBudget checks the build time and memory of the automata.
func TestBuildBudget(t *testing.T) {
	var size int
	for _, s := range scripts {
		size += 4 * len(s.load().edges)
	}
	if size > 1500<<10 {
		t.Errorf("automata use %d bytes, budget 1.5 MB", size)
	}
	if testing.Short() || raceEnabled || testing.CoverMode() != "" {
		return
	}
	for _, s := range scripts {
		gz, _ := data.ReadFile("data/" + s.file)
		start := time.Now()
		var best time.Duration
		for range 3 {
			start = time.Now()
			if _, err := build(gz); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); best == 0 || d < best {
				best = d
			}
		}
		// Loose, to catch a blow-up, not a slow machine: CI runners are
		// shared. The design budget is 50 ms for Khmer, 15 ms for Thai.
		limit := 400 * time.Millisecond
		t.Logf("%s: %v, %d edges", s.code, best, len(s.load().edges))
		if best > limit {
			t.Errorf("%s: build took %v", s.code, best)
		}
	}
}

func TestHeap(t *testing.T) {
	if testing.Short() || raceEnabled || testing.CoverMode() != "" {
		t.Skip("measures the heap")
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var keep []*dafsa
	for _, s := range scripts {
		gz, _ := data.ReadFile("data/" + s.file)
		d, err := build(gz)
		if err != nil {
			t.Fatal(err)
		}
		keep = append(keep, d)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	grown := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("heap after building all four: %d bytes", grown)
	if grown > 1600<<10 {
		t.Errorf("heap grew by %d bytes, budget 1.5 MB", grown)
	}
	runtime.KeepAlive(keep)
}

func TestBadLists(t *testing.T) {
	gz, _ := data.ReadFile("data/thai.gz")
	if _, err := build(gz[:len(gz)/2]); err == nil {
		t.Error("truncated list built")
	}
	if _, err := build([]byte("not gzip")); err == nil {
		t.Error("non-gzip list built")
	}
	if _, err := build(nil); err == nil {
		t.Error("empty input built")
	}
}

func BenchmarkBuild(b *testing.B) {
	for _, s := range scripts {
		gz, _ := data.ReadFile("data/" + s.file)
		b.Run(s.code, func(b *testing.B) {
			for b.Loop() {
				if _, err := build(gz); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
