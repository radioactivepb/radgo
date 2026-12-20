package cascade

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

func xa(t *testing.T) selector.Element {
	t.Helper()
	doc := html.ParseString("<x-a></x-a>")
	return selector.HTML(doc.FirstChild.LastChild.FirstChild)
}

// TestLoadContext checks that Load passes its context to ImportLoader
// and compiles the imports, so Style makes no loader calls (#152).
func TestLoadContext(t *testing.T) {
	type key struct{}
	var mu sync.Mutex
	var calls []string
	c := New(nil)
	c.Loader = func(string) (*Sheet, error) {
		t.Error("Loader called although ImportLoader is set")
		return nil, errors.New("no")
	}
	c.ImportLoader = func(ctx context.Context, u string) (*Sheet, error) {
		mu.Lock()
		calls = append(calls, u)
		mu.Unlock()
		if ctx.Value(key{}) != "load" {
			t.Errorf("ImportLoader(%s) got a context without Load's value", u)
		}
		return NewSheet(`x-a { color: red }`, Author), nil
	}
	s := NewSheet(`@import "a.css";`, Author)
	s.URL = "https://x.test/index.css"
	c.Add(s)
	if err := c.Load(context.WithValue(context.Background(), key{}, "load")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, " "); got != "https://x.test/a.css" {
		t.Fatalf("loaded %q", got)
	}
	if v := val(c.Style(xa(t), Options{}), "color"); v != "red" {
		t.Errorf("color = %q, want red", v)
	}
	if len(calls) != 1 {
		t.Errorf("Style loaded again: %v", calls)
	}
	// Nothing new: Load does nothing.
	if err := c.Load(context.Background()); err != nil || len(calls) != 1 {
		t.Errorf("second Load: err %v, %d calls", err, len(calls))
	}
}

// TestLoadCancelled checks that a cancelled Load reports ctx.Err(),
// leaves the sheet uncompiled, and that a later Load finishes it.
func TestLoadCancelled(t *testing.T) {
	c := New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	blocked := true
	c.ImportLoader = func(lctx context.Context, u string) (*Sheet, error) {
		if blocked {
			cancel()
			<-lctx.Done() // a loader that waits on the network until cancelled
			return nil, lctx.Err()
		}
		return NewSheet(`x-a { color: red }`, Author), nil
	}
	c.Add(NewSheet(`@import "https://x.test/a.css";`, Author))
	err := c.Load(ctx)
	if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "cascade: ") {
		t.Fatalf("Load = %v, want a cascade: error wrapping context.Canceled", err)
	}
	// Already cancelled: no loader call at all.
	if err := c.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load(done ctx) = %v", err)
	}
	blocked = false
	if err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := val(c.Style(xa(t), Options{}), "color"); v != "red" {
		t.Errorf("color = %q, want red (cancelled compile was kept)", v)
	}
}

// TestLoadStaleCompile checks that an Update during Load makes Load
// drop the compile it started, so the next query compiles again.
func TestLoadStaleCompile(t *testing.T) {
	c := New(nil)
	s := NewSheet(`@import "https://x.test/a.css";`, Author)
	color := "red"
	n := 0
	c.ImportLoader = func(context.Context, string) (*Sheet, error) {
		n++
		src := "x-a { color: " + color + " }"
		if n == 1 {
			color = "blue"
			c.Update(s) // the lock is not held while loading
		}
		return NewSheet(src, Author), nil
	}
	c.Add(s)
	if err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := val(c.Style(xa(t), Options{}), "color"); v != "blue" {
		t.Errorf("color = %q, want blue (stale compile installed)", v)
	}
	if n != 2 {
		t.Errorf("%d loader calls, want 2", n)
	}
}

// TestStyleUsesImportLoader checks that a compile started by Style
// uses ImportLoader with a live context.
func TestStyleUsesImportLoader(t *testing.T) {
	c := New(nil)
	c.ImportLoader = func(ctx context.Context, _ string) (*Sheet, error) {
		if ctx == nil || ctx.Err() != nil {
			t.Error("bad context")
		}
		return NewSheet(`x-a { color: red }`, Author), nil
	}
	c.Add(NewSheet(`@import "https://x.test/a.css";`, Author))
	if v := val(c.Style(xa(t), Options{}), "color"); v != "red" {
		t.Errorf("color = %q, want red", v)
	}
}

func TestDocumentSheetsContext(t *testing.T) {
	doc := html.ParseString(`<link rel=stylesheet href=a.css><style>x{}</style><link rel=stylesheet href=b.css><link rel=stylesheet href=c.css>`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var loaded []string
	load := func(lctx context.Context, u string) (*Sheet, error) {
		loaded = append(loaded, u)
		if strings.HasSuffix(u, "b.css") {
			cancel()
			return nil, lctx.Err()
		}
		return NewSheet("", Author), nil
	}
	sheets, err := DocumentSheetsContext(ctx, doc, "https://x.test/", load)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(sheets) != 2 || sheets[0].URL != "https://x.test/a.css" {
		t.Errorf("got %d sheets before the cancel, want a.css and the <style>", len(sheets))
	}
	if strings.Join(loaded, " ") != "https://x.test/a.css https://x.test/b.css" {
		t.Errorf("loaded %v (c.css should not be tried)", loaded)
	}
	// Not cancelled: same result as DocumentSheets.
	all, err := DocumentSheetsContext(context.Background(), doc, "https://x.test/", func(_ context.Context, u string) (*Sheet, error) {
		return NewSheet("", Author), nil
	})
	if err != nil || len(all) != 4 {
		t.Errorf("DocumentSheetsContext = %d sheets, %v", len(all), err)
	}
	if n := len(DocumentSheets(doc, "https://x.test/", func(string) (*Sheet, error) { return NewSheet("", Author), nil })); n != 4 {
		t.Errorf("DocumentSheets = %d sheets", n)
	}
}

func TestDocumentSheetsContextKeepsLoaded(t *testing.T) {
	doc := html.ParseString(`<link rel=stylesheet href=a.css><link rel=stylesheet href=b.css>`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var loaded int
	sheets, err := DocumentSheetsContext(ctx, doc, "https://x.test/", func(_ context.Context, u string) (*Sheet, error) {
		loaded++
		cancel() // done during a call that still succeeds
		return NewSheet("", Author), nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(sheets) != 1 || loaded != 1 {
		t.Errorf("got %d sheets after %d loads, want the one that loaded and no more", len(sheets), loaded)
	}
}
