package vt

import (
	"fmt"
	"testing"
)

// setTableLimits shrinks the cluster and link tables for one test.
func setTableLimits(t *testing.T, clusters, links int) {
	oc, ol := maxClusters, maxLinks
	maxClusters, maxLinks = clusters, links
	t.Cleanup(func() { maxClusters, maxLinks = oc, ol })
}

// Clusters and links are per screen: one pane filling its tables doesn't
// take them from another (lead decision a, review R1).
func TestTablesPerScreen(t *testing.T) {
	setTableLimits(t, 8, 8)
	a, b := NewScreen(40, 2, nil), NewScreen(40, 2, nil)
	feed(b, "q\u0301\x1b]8;;https://b.example\x1b\\L\x1b]8;;\x1b\\")
	// Fill a's tables with clusters and links that stay on screen.
	for i := 0; i < 20; i++ {
		feed(a, fmt.Sprintf("%c\u0301\x1b]8;;https://a.example/%d\x1b\\L\x1b]8;;\x1b\\", '0'+i%10, i))
	}
	if n := len(a.clusters.text); n != 8 {
		t.Errorf("a has %d clusters, want 8 (full)", n)
	}
	feed(b, "\r\n\x1b[Cq\u0323\x1b]8;;https://b.example/2\x1b\\M\x1b]8;;\x1b\\")
	if got := b.CellText(b.Cell(1, 1)); got != "q\u0323" {
		t.Errorf("b cluster %q", got)
	}
	if got := b.LinkURI(b.Cell(2, 1).Link); got != "https://b.example/2" {
		t.Errorf("b link %q", got)
	}
	if got := b.CellText(b.Cell(0, 0)); got != "q\u0301" {
		t.Errorf("b first cluster %q", got)
	}
	// An id from a means nothing in b.
	if id := a.Cell(30, 0).Rune; IsCluster(id) && b.ClusterText(id) == a.ClusterText(id) {
		t.Errorf("a's cluster %q also in b", a.ClusterText(id))
	}
}

// When a table is full, ids no cell uses any more are reclaimed; the ones
// on screen and in the history keep their text.
func TestTablesReclaim(t *testing.T) {
	setTableLimits(t, 4, 4)
	s := NewScreen(20, 3, &Options{Scrollback: 10})
	feed(s, "x\u0301\x1b]8;;https://kept\x1b\\K\x1b]8;;\x1b\\\r\n\r\n\r\n") // scrolls into the history
	for i := 0; i < 30; i++ {
		feed(s, fmt.Sprintf("\x1b[2;1H\x1b[2K%c\u0302\x1b]8;;https://x/%d\x1b\\L\x1b]8;;\x1b\\", '0'+i%10, i))
		l := s.Line(1)
		if got, want := s.CellText(l[0]), fmt.Sprintf("%c\u0302", '0'+i%10); got != want {
			t.Fatalf("round %d: cell %q, want %q", i, got, want)
		}
		if got, want := s.LinkURI(l[1].Link), fmt.Sprintf("https://x/%d", i); got != want {
			t.Fatalf("round %d: link %q, want %q", i, got, want)
		}
	}
	h := s.AbsLine(s.FirstLine())
	if got := s.CellText(h[0]); got != "x\u0301" {
		t.Errorf("history cluster %q", got)
	}
	if got := s.LinkURI(h[1].Link); got != "https://kept" {
		t.Errorf("history link %q", got)
	}
	if len(s.clusters.text) > 4 || len(s.links.keys) > 4 {
		t.Errorf("tables grew past their limit: %d, %d", len(s.clusters.text), len(s.links.keys))
	}
}

// With every id in use, a new mark is dropped and a new link is plain
// text; the screen doesn't rescan its cells for each one.
func TestTablesFullInUse(t *testing.T) {
	setTableLimits(t, 4, 4)
	s := NewScreen(80, 2, nil)
	for i := 0; i < 4; i++ {
		feed(s, fmt.Sprintf("%c\u0301\x1b]8;;https://x/%d\x1b\\L\x1b]8;;\x1b\\", '0'+i, i))
	}
	feed(s, "q\u0301\x1b]8;;https://y\x1b\\L\x1b]8;;\x1b\\")
	if got := s.CellText(s.Cell(8, 0)); got != "q" {
		t.Errorf("mark kept in a full table: %q", got)
	}
	if s.Cell(9, 0).Link != 0 {
		t.Error("link made in a full table")
	}
	// The miss scanned the cells and found nothing to free: the next
	// misses wait instead of scanning again.
	if s.clusters.wait == 0 {
		t.Error("no wait: a full table would be scanned on every miss")
	}
}
