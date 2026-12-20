package kv_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/storage/kv"
)

func Example() {
	dir, _ := os.MkdirTemp("", "kv")
	defer os.RemoveAll(dir)
	db, err := kv.Open(filepath.Join(dir, "app.db"), nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	// Update runs a write transaction and commits it if fn returns nil.
	err = db.Update(func(tx *kv.Tx) error {
		b, err := tx.CreateBucketIfNotExists("users")
		if err != nil {
			return err
		}
		for _, name := range []string{"carol", "alice", "bob"} {
			if err := b.Put([]byte(name), []byte("profile of "+name)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}

	// View runs a read transaction: a consistent snapshot.
	db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket("users")
		if err != nil {
			return err
		}
		v, ok, _ := b.Get([]byte("bob"))
		fmt.Println(string(v), ok)
		for kvp, err := range b.Scan(nil, nil) { // keys in order
			if err != nil {
				return err
			}
			fmt.Println(string(kvp[0]))
		}
		return nil
	})
	// Output:
	// profile of bob true
	// alice
	// bob
	// carol
}
