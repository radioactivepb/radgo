package recent_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/sys/recent"
)

func ExampleAdd() {
	// After the user opened or saved a document.
	if err := recent.Add(context.Background(), "/home/me/notes/plan.md", nil); err != nil {
		log.Print(err)
	}
}

func ExampleXBEL() {
	dir, _ := os.MkdirTemp("", "recent-example")
	defer os.RemoveAll(dir)
	doc := filepath.Join(dir, "plan.md")
	os.WriteFile(doc, []byte("# Plan\n"), 0o644)

	// A list in its own file; the zero XBEL is the user's own list.
	x := &recent.XBEL{Path: filepath.Join(dir, "recently-used.xbel")}
	ctx := context.Background()
	x.Add(ctx, doc, &recent.Options{AppName: "notes", MIMEType: "text/markdown"})
	x.Add(ctx, doc, &recent.Options{AppName: "notes"})
	items, err := x.List(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, it := range items {
		fmt.Println(filepath.Base(it.Path), it.MIMEType, it.Apps[0].Name, it.Apps[0].Count)
	}
	// Output:
	// plan.md text/markdown notes 2
}

func ExampleMRU() {
	dir, _ := os.MkdirTemp("", "recent-example")
	defer os.RemoveAll(dir)

	m, err := recent.OpenMRU(filepath.Join(dir, "recent.json"), 3)
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range []string{"a.cad", "b.cad", "c.cad", "a.cad", "d.cad"} {
		m.Add(p)
	}
	fmt.Println(m.Items())
	// Output:
	// [d.cad a.cad c.cad]
}
