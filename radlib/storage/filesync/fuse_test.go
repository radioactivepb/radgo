package filesync

import "testing"

// staleTree shows a file that was moved with its change time of before, until
// it is opened, as the kernel does for FUSE drivers without RENAME_NOREPLACE.
type staleTree struct {
	tree
	old map[string]int64
}

func (t staleTree) move(from, to string) error {
	n, err := t.tree.lstat(from)
	if err == nil {
		err = t.tree.move(from, to)
	}
	if err == nil && n.kind == kindFile {
		t.old[to] = n.ctime
	}
	return err
}

func (t staleTree) stale(p string, n node) node {
	if c, ok := t.old[p]; ok {
		n.ctime = c
	}
	return n
}

func (t staleTree) lstat(p string) (node, error) {
	n, err := t.tree.lstat(p)
	return t.stale(p, n), err
}

func (t staleTree) open(p string, want node) (source, error) {
	n, err := t.tree.lstat(p)
	if err != nil {
		return nil, err
	}
	if !t.stale(p, n).sameStamp(want) {
		return nil, ErrChanged
	}
	if _, ok := t.old[p]; ok {
		delete(t.old, p)
		return staleSource{}, nil
	}
	return t.tree.open(p, want)
}

// staleSource is an open file that looks other than before it was opened.
type staleSource struct{}

func (staleSource) Read([]byte) (int, error) { return 0, ErrChanged }
func (staleSource) Close() error             { return nil }
func (staleSource) unchanged() error         { return ErrChanged }

// TestStaleChangeTime: deletions and new versions get through where a file
// that was just moved aside has its old change time for a while. They never
// did on ciopfs.
func TestStaleChangeTime(t *testing.T) {
	w := newWorld(t, 1)
	w.syncer().wrap = func(side Side, t tree) tree { return staleTree{t, map[string]int64{}} }
	w.disks[A].write("a", "1", false)
	w.disks[A].write("b", "1", false)
	w.settle()
	w.now = w.now.Add(1e10)
	w.disks[A].removeAll("a")
	w.disks[A].write("b", "2", false)
	w.settle()
	w.check()
	if got := onlyFiles(w.disks[B].files(false)); len(got) != 1 || got["b"] != "2" {
		t.Errorf("B has %v", got)
	}
}
