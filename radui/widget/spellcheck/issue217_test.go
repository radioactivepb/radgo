package spellcheck

import (
	"runtime"
	"strings"
	"testing"
)

// radui-go issue #217: the cache was bounded by a count of lines only,
// so each edited version of a long line stayed in it.
func TestIssue217CacheBoundedByBytes(t *testing.T) {
	c := New(testDict(t))
	base := strings.Repeat("the cat sat on the mat ", 1<<18/23) // ~256 KB line
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	line := base
	for k := 0; k < 64; k++ { // 64 keystrokes in the line: 16 MB of versions
		line = line[:k] + "x" + line[k:]
		c.StyleLine(0, line)
	}
	line = ""
	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(c)
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 8<<20 {
		t.Errorf("checker keeps %d MB after 64 edits to one 256 KB line", grew>>20)
	}
	if len(c.long) > cacheLongLines {
		t.Errorf("%d long lines kept, want at most %d", len(c.long), cacheLongLines)
	}
}

// A long line is checked once, however often it is styled, and the
// newest long lines are kept.
func TestIssue217LongLinesCached(t *testing.T) {
	c := New(testDict(t))
	lines := make([]string, cacheLongLines+1)
	for i := range lines {
		lines[i] = strings.Repeat("zzz ", cacheLongLine/4+i+1)
		c.StyleLine(i, lines[i])
	}
	if len(c.long) != cacheLongLines || c.long[0].line != lines[len(lines)-1] {
		t.Fatalf("long lines kept: %d, newest first: %v", len(c.long), c.long[0].line == lines[len(lines)-1])
	}
	for _, l := range c.long {
		if l.line == lines[0] {
			t.Error("oldest long line not dropped")
		}
	}
	// Styling a kept line again finds it and moves it to the front.
	m := c.misspellings(lines[1])
	if c.long[0].line != lines[1] || len(m) == 0 || &m[0] != &c.long[0].m[0] {
		t.Error("kept long line not found or not moved to the front")
	}
	if len(c.cur) != 0 {
		t.Errorf("long lines put in the map: %d entries", len(c.cur))
	}
}

// Short lines rotate to the old generation once cur holds cacheBytes of
// text, not only after cacheLines lines.
func TestIssue217RotateByBytes(t *testing.T) {
	c := New(testDict(t))
	c.StyleLine(0, "zzz")
	line := strings.Repeat("a", cacheLongLine)
	for i := 0; c.prev == nil; i++ {
		if i > cacheBytes/cacheLongLine+1 {
			t.Fatal("cur never rotated by bytes")
		}
		c.StyleLine(0, line[:len(line)-i-1])
	}
	if _, ok := c.prev["zzz"]; !ok {
		t.Error("old generation not kept as prev")
	}
	if c.curBytes > cacheBytes {
		t.Errorf("cur holds %d bytes, over %d", c.curBytes, cacheBytes)
	}
}
