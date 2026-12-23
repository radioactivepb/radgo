package filesync

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
)

// hookTree calls hook before every operation. An error from it is returned
// instead of doing the operation.
type hookTree struct {
	tree
	hook func(op string, paths ...string) error
}

func (h hookTree) list(d string) ([]node, error) {
	if err := h.hook("list", d); err != nil {
		return nil, err
	}
	return h.tree.list(d)
}
func (h hookTree) lstat(p string) (node, error) {
	if err := h.hook("lstat", p); err != nil {
		return node{}, err
	}
	return h.tree.lstat(p)
}
func (h hookTree) open(p string, want node) (source, error) {
	if err := h.hook("open", p); err != nil {
		return nil, err
	}
	s, err := h.tree.open(p, want)
	if err != nil {
		return nil, err
	}
	return hookSource{s, h, p}, nil
}
func (h hookTree) create(p string, perm fs.FileMode, exact bool) (sink, error) {
	if err := h.hook("create", p); err != nil {
		return nil, err
	}
	s, err := h.tree.create(p, perm, exact)
	if err != nil {
		return nil, err
	}
	return hookSink{s, h, p}, nil
}
func (h hookTree) move(a, b string) error {
	if err := h.hook("move", a, b); err != nil {
		return err
	}
	return h.tree.move(a, b)
}
func (h hookTree) swap(a, b string) error {
	if err := h.hook("swap", a, b); err != nil {
		return err
	}
	return h.tree.swap(a, b)
}
func (h hookTree) remove(p string) error {
	if err := h.hook("remove", p); err != nil {
		return err
	}
	return h.tree.remove(p)
}
func (h hookTree) mkdir(p string, perm fs.FileMode) error {
	if err := h.hook("mkdir", p); err != nil {
		return err
	}
	return h.tree.mkdir(p, perm)
}
func (h hookTree) rmdir(p string) error {
	if err := h.hook("rmdir", p); err != nil {
		return err
	}
	return h.tree.rmdir(p)
}
func (h hookTree) syncDirs(dirs []string) []error {
	errs := make([]error, len(dirs))
	for i, p := range dirs {
		if errs[i] = h.hook("syncdir", p); errs[i] == nil {
			errs[i] = h.tree.syncDirs(dirs[i : i+1])[0]
		}
	}
	return errs
}
func (h hookTree) flush(files []io.Closer) []error {
	errs := make([]error, len(files))
	for i, f := range files {
		var p string
		switch s := f.(type) {
		case hookSink:
			p, f = s.p, s.sink
		case hookSource:
			p, f = s.p, s.source
		}
		if errs[i] = h.hook("flush", p); errs[i] == nil {
			errs[i] = h.tree.flush([]io.Closer{f})[0]
		}
	}
	return errs
}

func (h hookTree) clock(name string) (int64, error) {
	if err := h.hook("clock", name); err != nil {
		return 0, err
	}
	return h.tree.clock(name)
}

type hookSource struct {
	source
	h hookTree
	p string
}

func (s hookSource) Read(b []byte) (int, error) {
	if err := s.h.hook("read", s.p); err != nil {
		return 0, err
	}
	return s.source.Read(b)
}
func (s hookSource) unchanged() error {
	if err := s.h.hook("unchanged", s.p); err != nil {
		return err
	}
	return s.source.unchanged()
}

type hookSink struct {
	sink
	h hookTree
	p string
}

func (s hookSink) Write(b []byte) (int, error) {
	if err := s.h.hook("write", s.p); err != nil {
		return 0, err
	}
	return s.sink.Write(b)
}
func (s hookSink) finish(mtime int64) error {
	if err := s.h.hook("finish", s.p); err != nil {
		return err
	}
	return s.sink.finish(mtime)
}

var errUnsupportedSwap = fmt.Errorf("no swap here: %w", errors.ErrUnsupported)
