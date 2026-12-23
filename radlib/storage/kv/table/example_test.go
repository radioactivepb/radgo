package table_test

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

type Episode struct {
	ID        uint64
	Feed      string
	Title     string
	Published time.Time
}

func Example() {
	dir, _ := os.MkdirTemp("", "table")
	defer os.RemoveAll(dir)
	db, err := kv.Open(filepath.Join(dir, "podcasts.db"), nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	episodes, err := table.New(db, table.Schema[Episode]{
		Name: "episodes",
		Key:  func(e Episode) []byte { return table.Uint64(e.ID) },
		Indexes: []table.Index[Episode]{
			// By feed, then by date within the feed.
			{Name: "feed", Key: func(e Episode) []byte {
				return table.Tuple([]byte(e.Feed), table.Time(e.Published))
			}},
		},
	})
	if err != nil {
		panic(err)
	}

	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	err = db.Update(func(tx *kv.Tx) error {
		for i, title := range []string{"Pilot", "Sequel", "Finale"} {
			for _, feed := range []string{"go-time", "gardening"} {
				id, err := episodes.NextSequence(tx)
				if err != nil {
					return err
				}
				e := Episode{ID: id, Feed: feed, Title: title, Published: day.AddDate(0, 0, i)}
				if err := episodes.Put(tx, e); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}

	// The two newest episodes of one feed.
	err = db.View(func(tx *kv.Tx) error {
		q := table.Query{Index: "feed", Prefix: table.Tuple([]byte("go-time")), Reverse: true, Limit: 2}
		for e, err := range episodes.Find(tx, q) {
			if err != nil {
				return err
			}
			fmt.Println(e.ID, e.Title, e.Published.UTC().Format(time.DateOnly)) // CBOR times come back in Local
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	// Output:
	// 5 Finale 2026-12-03
	// 3 Sequel 2026-12-02
}

type Photo struct {
	Path   string
	Hash   string
	Albums []string
}

func ExampleCollection_Page() {
	dir, _ := os.MkdirTemp("", "table")
	defer os.RemoveAll(dir)
	db, _ := kv.Open(filepath.Join(dir, "photos.db"), nil)
	defer db.Close()

	photos, err := table.New(db, table.Schema[Photo]{
		Name: "photos",
		Key:  func(p Photo) []byte { return []byte(p.Path) },
		Indexes: []table.Index[Photo]{
			{Name: "hash", Unique: true, Key: func(p Photo) []byte { return []byte(p.Hash) }},
			{Name: "album", Keys: func(p Photo) [][]byte {
				var ks [][]byte
				for _, a := range p.Albums {
					ks = append(ks, []byte(a))
				}
				return ks
			}},
		},
	})
	if err != nil {
		panic(err)
	}
	db.Update(func(tx *kv.Tx) error {
		for i := range 5 {
			p := Photo{Path: fmt.Sprintf("img%d.jpg", i), Hash: fmt.Sprint(i), Albums: []string{"all"}}
			if i%2 == 0 {
				p.Albums = append(p.Albums, "even")
			}
			if err := photos.Put(tx, p); err != nil {
				return err
			}
		}
		// The same picture under another name is refused.
		err := photos.Put(tx, Photo{Path: "copy.jpg", Hash: "3"})
		fmt.Println(err)
		return nil
	})

	q := table.Query{Index: "album", Value: []byte("all"), Limit: 2}
	for {
		var page []Photo
		var next []byte
		db.View(func(tx *kv.Tx) (err error) {
			page, next, err = photos.Page(tx, q)
			return err
		})
		for _, p := range page {
			fmt.Print(p.Path, " ")
		}
		fmt.Println("|")
		if next == nil {
			break
		}
		q.After = next
	}
	// Output:
	// table: duplicate value "3" in unique index "hash" (held by key "img3.jpg")
	// img0.jpg img1.jpg |
	// img2.jpg img3.jpg |
	// img4.jpg |
}
