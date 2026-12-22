package filesync_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/filesync"
	"git.radon.win/radon/radgo/radlib/text/glob"
)

// folders makes two folders for an example, a with some files.
func folders(files ...string) (dir string, a, b filesync.Folder) {
	dir, err := os.MkdirTemp("", "filesync")
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			log.Fatal(err)
		}
	}
	for _, f := range files {
		save(filepath.Join(dir, "a", f), "This is "+f)
	}
	if a, err = filesync.Dir(filepath.Join(dir, "a"), nil); err != nil {
		log.Fatal(err)
	}
	if b, err = filesync.Dir(filepath.Join(dir, "b"), nil); err != nil {
		log.Fatal(err)
	}
	return dir, a, b
}

func save(path, text string) {
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		log.Fatal(err)
	}
}

func Example() {
	dir, a, b := folders("letter.txt", "list.txt")
	defer os.RemoveAll(dir)

	s, err := filesync.New(a, b, filepath.Join(dir, "state"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	sync := func() {
		res, err := s.Sync(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		for _, action := range res.Done {
			fmt.Println(action)
		}
	}

	sync()
	fmt.Println("---")
	save(filepath.Join(dir, "b", "letter.txt"), "Dear Ann,")
	os.Remove(filepath.Join(dir, "a", "list.txt"))
	sync()
	// Output:
	// copy B letter.txt
	// copy B list.txt
	// ---
	// replace A letter.txt
	// delete B list.txt
}

// Show what a sync would do, and ask before it deletes many files.
func ExampleSyncer_Plan() {
	dir, a, b := folders("1.jpg", "2.jpg", "3.jpg")
	defer os.RemoveAll(dir)
	s, err := filesync.New(a, b, filepath.Join(dir, "state"), &filesync.Options{MaxDeletes: 2})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.Sync(ctx); err != nil {
		log.Fatal(err)
	}

	// The user empties folder a.
	for _, f := range []string{"1.jpg", "2.jpg", "3.jpg"} {
		os.Remove(filepath.Join(dir, "a", f))
	}
	_, err = s.Sync(ctx)
	var stop *filesync.DeleteError
	if !errors.As(err, &stop) {
		log.Fatal(err)
	}
	fmt.Println(stop)

	plan, err := s.Plan(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, action := range plan.Actions {
		fmt.Println("would", action)
	}
	plan.AllowDeletes = true // after the user has said yes
	res, err := s.Apply(ctx, plan)
	fmt.Println(len(res.Done), "deleted", err)
	// Output:
	// filesync: folder A holds none of its files as they were, so 3 of 3 files would be deleted from folder B
	// would delete B 1.jpg
	// would delete B 2.jpg
	// would delete B 3.jpg
	// 3 deleted <nil>
}

// Leave some files alone, keep old versions for a week, and show progress.
func ExampleOptions() {
	dir, a, b := folders("photo.jpg", "photo.tmp")
	defer os.RemoveAll(dir)

	ignore := glob.NewIgnore(nil)
	if err := ignore.AddLines("", "*.tmp", "cache/"); err != nil {
		log.Fatal(err)
	}
	s, err := filesync.New(a, b, filepath.Join(dir, "state"), &filesync.Options{
		Ignore:  ignore,
		KeepOld: 7 * 24 * time.Hour,
		OnProgress: func(p filesync.Progress) {
			if p.Stage == filesync.Applying && p.Done == p.Total {
				fmt.Printf("%d of %d done, %d bytes\n", p.Done, p.Total, p.Bytes)
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Sync(context.Background()); err != nil {
		log.Fatal(err)
	}
	// Output: 1 of 1 done, 17 bytes
}
