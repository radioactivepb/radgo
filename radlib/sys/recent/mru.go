package recent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
)

// Limits for MRU lists.
const (
	// DefaultMRUSize is how many items an MRU keeps when OpenMRU is given
	// no size.
	DefaultMRUSize = 10

	// maxMRUFile is the largest MRU file read, 1 MiB.
	maxMRUFile = 1 << 20
)

// MRU is an app's own most-recently-used list, such as the items of its
// "Open Recent" menu, newest first and kept in a file of its own. Items
// are strings: usually paths, but URLs, project names or search terms
// work as well. Every change is written to the file at once, replacing
// it atomically. An MRU is safe for concurrent use; when two processes
// share the file, the last one to change it wins.
//
// The desktop's own list (Add) and an MRU are separate: an app usually
// records an opened file in both, and builds its menu from the MRU,
// which no other program changes.
type MRU struct {
	mu    sync.Mutex
	path  string
	size  int
	items []string
}

// mruFile is the MRU file format: {"items": [...]}, newest first.
type mruFile struct {
	Items []string `json:"items"`
}

// OpenMRU reads the MRU list kept in the file at path, which need not
// exist yet, keeping at most size items (zero or less means
// DefaultMRUSize). A file holding more items is cut to size; a file over
// 1 MiB gives an error wrapping ErrTooLarge, and one that does not parse
// gives its parse error, so a damaged file is never overwritten silently.
// The file is written, with mode 0600, only when the list changes; its
// folder must exist by then.
func OpenMRU(path string, size int) (*MRU, error) {
	if path == "" {
		return nil, errors.New("recent: empty MRU path")
	}
	if size <= 0 {
		size = DefaultMRUSize
	}
	m := &MRU{path: path, size: size}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMRUFile+1))
	if err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	if len(data) > maxMRUFile {
		return nil, fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, path, maxMRUFile)
	}
	var mf mruFile
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("recent: %s: %w", path, err)
	}
	seen := map[string]bool{"": true}
	for _, it := range mf.Items {
		if len(m.items) == size {
			break
		}
		if !seen[it] {
			seen[it] = true
			m.items = append(m.items, it)
		}
	}
	return m, nil
}

// Items returns the list, newest first.
func (m *MRU) Items() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.items)
}

// Add puts item first in the list, moving it there if it is already in
// it and dropping the oldest item when the list is full, and writes the
// file. An empty item is refused. On a write error the list in memory is
// left unchanged. An item that is not valid UTF-8 is refused, since the
// file could not keep it as it is.
func (m *MRU) Add(item string) error {
	if item == "" {
		return errors.New("recent: empty MRU item")
	}
	if !utf8.ValidString(item) {
		return fmt.Errorf("recent: MRU item %q is not valid UTF-8", item)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make([]string, 0, m.size)
	next = append(next, item)
	for _, it := range m.items {
		if it != item && len(next) < m.size {
			next = append(next, it)
		}
	}
	return m.set(next)
}

// Remove takes item out of the list and writes the file if it was there.
func (m *MRU) Remove(item string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.items, item) {
		return nil
	}
	return m.set(slices.DeleteFunc(slices.Clone(m.items), func(s string) bool { return s == item }))
}

// Clear empties the list and writes the file.
func (m *MRU) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set(nil)
}

// set writes items to the file and, if that worked, makes them the list.
func (m *MRU) set(items []string) error {
	data, err := json.MarshalIndent(mruFile{Items: append([]string{}, items...)}, "", "\t")
	if err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	if err := atomicfile.WriteFile(m.path, append(data, '\n'), &atomicfile.Options{Perm: 0o600}); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	m.items = items
	return nil
}
