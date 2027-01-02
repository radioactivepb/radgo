package main

import (
	"errors"
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
	"strings"
)

type task struct {
	ID    uint64
	Title string
	Done  bool
}
type store struct {
	*kv.DB
	tasks *table.Collection[task]
}

func open(path string) (*store, error) {
	db, err := kv.Open(path, nil)
	if err != nil {
		return nil, err
	}
	tasks, err := table.New(db, table.Schema[task]{Name: "tasks", Key: func(t task) []byte { return table.Uint64(t.ID) }, Indexes: []table.Index[task]{{Name: "status", Key: func(t task) []byte {
		return table.Tuple([]byte(t.state()), table.Uint64(t.ID))
	}}}})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &store{db, tasks}, nil
}

func (t task) state() string {
	if t.Done {
		return "Done"
	}
	return "Open"
}

func (s *store) save(t task) error {
	t.Title = strings.TrimSpace(t.Title)
	if t.Title == "" {
		return errors.New("Enter a task title")
	}
	return s.Update(func(tx *kv.Tx) error {
		if t.ID == 0 {
			id, err := s.tasks.NextSequence(tx)
			if err != nil {
				return err
			}
			t.ID = id
		}
		return s.tasks.Put(tx, t)
	})
}
func (s *store) list(state, filter string) (rows []task, err error) {
	q := table.Query{Reverse: true}
	if state != "All" {
		q.Index = "status"
		q.Prefix = table.Tuple([]byte(state))
	}
	filter = strings.ToLower(filter)
	err = s.View(func(tx *kv.Tx) error {
		for t, err := range s.tasks.Find(tx, q) {
			if err != nil {
				return err
			}
			if strings.Contains(strings.ToLower(t.Title), filter) {
				rows = append(rows, t)
			}
		}
		return nil
	})
	return
}
func (s *store) remove(id uint64) error {
	return s.Update(func(tx *kv.Tx) error { return s.tasks.Delete(tx, table.Uint64(id)) })
}
