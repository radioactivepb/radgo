//go:build !windows && !darwin

package mimeinfo

import (
	"os"
	"strings"
	"sync"
	"time"
)

// sysDB holds the system database, read again when the folders on the
// search path change.
var sysDB struct {
	mu      sync.Mutex
	db      *DB
	checked time.Time
	stamp   string
}

func system() backend {
	s := &sysDB
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.db != nil && now.Sub(s.checked) >= 0 && now.Sub(s.checked) < CheckInterval {
		return s.db
	}
	s.checked = now
	dirs := SearchPath()
	stamp := dirStamp(dirs)
	if s.db == nil || stamp != s.stamp {
		s.db, _ = Open(dirs)
		s.stamp = stamp
	}
	return s.db
}

// dirStamp names the folders and their modification times;
// update-mime-database replaces its files by renaming, which changes
// the folder's time.
func dirStamp(dirs []string) string {
	var b strings.Builder
	for _, d := range dirs {
		b.WriteString(d)
		if fi, err := os.Stat(d); err == nil {
			b.WriteString(fi.ModTime().UTC().Format(time.RFC3339Nano))
		}
		b.WriteByte(0)
	}
	return b.String()
}
