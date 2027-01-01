package widget

import "slices"

// savedWatch tells an editor's watchers (WatchModified) when its text goes
// from saved to modified or back.
type savedWatch struct {
	modified bool // as last told
	fs       []*func(bool)
}

func (s *savedWatch) watch(f func(modified bool)) (cancel func()) {
	p := &f
	s.fs = append(s.fs, p)
	return func() {
		s.fs = slices.DeleteFunc(slices.Clone(s.fs), func(x *func(bool)) bool { return x == p })
	}
}

// update tells the watchers that the text is modified, or not any more, if
// that is news. The editor calls it after every change and every mark.
func (s *savedWatch) update(modified bool) {
	if s.modified == modified {
		return
	}
	s.modified = modified
	for _, f := range slices.Clone(s.fs) {
		if s.modified != modified {
			return // a watcher marked the text: that update told the rest
		}
		if slices.Contains(s.fs, f) {
			(*f)(modified)
		}
	}
}
