package vt

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Every kind of cell comes back from history exactly as it went in.
func TestHistoryRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	styles := []Style{{}, {FG: 0x01000003}, {BG: 0x02123456, Attr: AttrBold}, {UL: 3, Attr: 0xffff}}
	runes := []rune{'a', ' ', '~', 0, 0x7f, 'é', '日', 0x10ffff, clusterBase + 5, '\t'}
	var h history
	h.setCap(64)
	var want [][]Cell
	for i := 0; i < 500; i++ {
		n := rng.Intn(40)
		l := make([]Cell, n)
		for x := range l {
			c := Cell{Rune: runes[rng.Intn(len(runes))], Width: uint8(rng.Intn(3)),
				Wrapped: rng.Intn(8) == 0, Link: uint16(rng.Intn(3)), Style: styles[rng.Intn(len(styles))]}
			if rng.Intn(2) == 0 {
				c = Cell{Rune: 'x', Width: 1}
			}
			l[x] = c
		}
		// Tails of blanks, plain or coloured.
		tail := blank(styles[rng.Intn(len(styles))])
		for x := n - rng.Intn(n+1); x < n; x++ {
			l[x] = tail
		}
		if rng.Intn(4) == 0 {
			fillCells(l, blank(Style{}))
		}
		cp := append([]Cell(nil), l...)
		if got := h.push(l); n > 0 && &got[0] != &l[0] {
			t.Fatal("push didn't hand the line back")
		}
		want = append(want, cp)
		if len(want) > 64 {
			want = want[1:]
		}
		for j := range want {
			for _, got := range [][]Cell{h.at(j), h.get(j)} {
				if !slices.Equal(got, want[j]) {
					t.Fatalf("push %d, line %d:\n got %v\nwant %v", i, j, got, want[j])
				}
			}
		}
	}
}

// A cached line shrinking to fewer characters is blanked past them.
func TestHistoryCacheReuse(t *testing.T) {
	s, _ := newTest(20, 2)
	s.SetScrollback(1000)
	for i := 0; i < 600; i++ {
		if i%cacheSize == 0 {
			feed(s, "a long line of text\r\n")
		} else {
			feed(s, fmt.Sprintf("%d\r\n", i))
		}
	}
	for pass := 0; pass < 2; pass++ {
		for n := s.FirstLine(); n < s.hist.total; n++ {
			l := s.AbsLine(n)
			want := s.hist.at(int(n - s.FirstLine()))
			if !slices.Equal(l, want) {
				t.Fatalf("line %d: %v, want %v", n, l, want)
			}
		}
	}
}

func heap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// P6: 10k lines of typical output take at most a quarter of what they
// would as cells.
func TestHistoryMemory(t *testing.T) {
	const cols, lines = 200, 10000
	cell := int(20)
	for _, tc := range []struct {
		name string
		line func(i int) string
	}{
		{"seq", func(i int) string { return fmt.Sprint(i + 1) }},
		{"ls", func(i int) string {
			return fmt.Sprintf("-rw-r--r--. 1 josh josh %8d Nov 26 10:%02d \x1b[01;34mdir%d\x1b[0m \x1b[01;32mfile-%d.go\x1b[0m", i*37, i%60, i, i)
		}},
	} {
		var b strings.Builder
		for i := 0; i < lines; i++ {
			b.WriteString(tc.line(i))
			b.WriteString("\r\n")
		}
		before := heap()
		s := NewScreen(cols, 50, nil)
		s.SetScrollback(lines)
		s.Write([]byte(b.String()))
		grew := int(heap()) - int(before)
		runtime.KeepAlive(s)
		used := s.hist.memory()
		cells := lines * cols * cell
		t.Logf("%s: history holds %d KB (heap grew %d KB); as cells it would be %d KB", tc.name, used>>10, grew>>10, cells>>10)
		if used > cells/4 {
			t.Errorf("%s: %d bytes, want under %d", tc.name, used, cells/4)
		}
	}
}
