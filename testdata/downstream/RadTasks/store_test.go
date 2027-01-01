package main

import (
	"errors"
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"path/filepath"
	"sync"
	"testing"
)

func TestPersistence(t *testing.T) {
	p := filepath.Join(t.TempDir(), "data.db")
	s, err := open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if second, err := open(p); !errors.Is(err, kv.ErrLocked) {
		if second != nil {
			second.Close()
		}
		t.Fatal(err)
	}
	if err = s.save(task{Title: "東京"}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.list("Open", "東京")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	item := rows[0]
	item.Done = true
	item.Title = "Ship"
	if err = s.save(item); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	if err = s.Update(func(tx *kv.Tx) error {
		item.Done = false
		if err := s.tasks.Put(tx, item); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = open(p)
	if err != nil {
		t.Fatal(err)
	}
	rows, err = s.list("Open", "")
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	rows, err = s.list("Done", "SHIP")
	if err != nil || len(rows) != 1 || rows[0].ID != item.ID {
		t.Fatal(rows, err)
	}
	if err = s.remove(item.ID); err != nil {
		t.Fatal(err)
	}
	rows, err = s.list("All", "")
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
func TestConcurrent(t *testing.T) {
	s, err := open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.save(task{Title: "test"}); err != nil {
				t.Error(err)
			}
			if _, err := s.list("All", ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rows, err := s.list("Open", "")
	if err != nil || len(rows) != 16 {
		t.Fatal(rows, err)
	}
}
