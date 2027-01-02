package install

import (
	"io/fs"
	"os"
	"time"
)

// Windows refuses to replace, rename or remove a file while somebody has it
// open without allowing that: a virus scanner, the search indexer, or
// whoever reads the record, as FindAllUsers does. Such a moment passes, so
// those steps are tried again.

// held reports whether err may pass by itself (set on Windows).
var held = func(error) bool { return false }

const (
	heldFor = 5 * time.Second  // the most one step is tried for
	heldAll = 10 * time.Second // the most spent in vain by one install
)

// patience is what an install or uninstall has spent on steps that never
// got through. A file that stays held costs heldFor once or twice, and
// after that each step is tried once.
type patience struct{ vain time.Duration }

// again runs step until it succeeds, fails with an error that does not
// pass, or has been tried long enough.
func (p *patience) again(step func() error) error {
	start := time.Now()
	limit := min(heldFor, heldAll-p.vain)
	delay := 5 * time.Millisecond
	for {
		err := step()
		if err == nil || !held(err) {
			return err
		}
		if time.Since(start) >= limit {
			p.vain += time.Since(start)
			return err
		}
		time.Sleep(delay)
		delay = min(2*delay, 100*time.Millisecond)
	}
}

func (p *patience) rename(from, to string) error {
	return p.again(func() error { return os.Rename(from, to) })
}

func (p *patience) remove(name string) error {
	return p.again(func() error { return os.Remove(name) })
}

func (p *patience) mkdir(name string, perm fs.FileMode) error {
	return p.again(func() error { return os.Mkdir(name, perm) })
}
