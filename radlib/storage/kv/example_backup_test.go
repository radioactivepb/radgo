package kv_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

func ExampleBucket_NextSequence() {
	dir, _ := os.MkdirTemp("", "kv")
	defer os.RemoveAll(dir)
	db, err := kv.Open(filepath.Join(dir, "app.db"), nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	for _, title := range []string{"Pilot", "Second episode"} {
		err := db.Update(func(tx *kv.Tx) error {
			b, err := tx.CreateBucketIfNotExists("episodes")
			if err != nil {
				return err
			}
			id, err := b.NextSequence()
			if err != nil {
				return err
			}
			// Zero-padded ids sort in the order they were made.
			key := fmt.Sprintf("%010d", id)
			fmt.Println(key, title)
			return b.Put([]byte(key), []byte(title))
		})
		if err != nil {
			panic(err)
		}
	}
	// Output:
	// 0000000001 Pilot
	// 0000000002 Second episode
}

func ExampleDB_CompactTo() {
	dir, _ := os.MkdirTemp("", "kv")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "app.db")
	db, err := kv.Open(path, nil)
	if err != nil {
		panic(err)
	}
	// Fill a bucket, then delete most of it.
	err = db.Update(func(tx *kv.Tx) error {
		b, err := tx.CreateBucket("photos")
		if err != nil {
			return err
		}
		for i := range 5000 {
			if err := b.Put(fmt.Appendf(nil, "photo%05d", i), make([]byte, 100)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	err = db.Update(func(tx *kv.Tx) error {
		b, err := tx.Bucket("photos")
		if err != nil {
			return err
		}
		for i := 100; i < 5000; i++ {
			if err := b.Delete(fmt.Appendf(nil, "photo%05d", i)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	before := db.Stats()

	// Back up the database as it is, then write a compacted copy, close
	// the database and put the copy in its place.
	if err := db.Backup(filepath.Join(dir, "app-backup.db")); err != nil {
		panic(err)
	}
	if err := db.CompactTo(path + ".compact"); err != nil {
		panic(err)
	}
	if err := db.Close(); err != nil {
		panic(err)
	}
	if err := os.Rename(path+".compact", path); err != nil {
		panic(err)
	}
	db, err = kv.Open(path, nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	after := db.Stats()
	fmt.Println(after.Size < before.Size/10, after.FreePages)
	// Output:
	// true 0
}
