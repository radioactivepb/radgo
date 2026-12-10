package lru

import (
	"context"
	"errors"
	"testing"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can silently drop an entry. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	c := &Cache[string, int]{}
	u := &Unlocked[string, int]{}
	panics := map[string]func(){
		"New":                 func() { New[string, int](8, nil) },
		"NewUnlocked":         func() { NewUnlocked[string, int](8, nil) },
		"Cache.Add":           func() { c.Add("a", 1) },
		"Cache.AddTTL":        func() { c.AddTTL("a", 1, 1) },
		"Cache.Cap":           func() { c.Cap() },
		"Cache.Contains":      func() { c.Contains("a") },
		"Cache.Cost":          func() { c.Cost() },
		"Cache.Get":           func() { c.Get("a") },
		"Cache.Keys":          func() { c.Keys() },
		"Cache.Len":           func() { c.Len() },
		"Cache.Peek":          func() { c.Peek("a") },
		"Cache.Purge":         func() { c.Purge() },
		"Cache.Remove":        func() { c.Remove("a") },
		"Cache.Resize":        func() { c.Resize(4) },
		"Cache.ResizeCost":    func() { c.ResizeCost(4) },
		"Unlocked.Add":        func() { u.Add("a", 1) },
		"Unlocked.AddTTL":     func() { u.AddTTL("a", 1, 1) },
		"Unlocked.Cap":        func() { u.Cap() },
		"Unlocked.Contains":   func() { u.Contains("a") },
		"Unlocked.Cost":       func() { u.Cost() },
		"Unlocked.Get":        func() { u.Get("a") },
		"Unlocked.Keys":       func() { u.Keys() },
		"Unlocked.Len":        func() { u.Len() },
		"Unlocked.Peek":       func() { u.Peek("a") },
		"Unlocked.Purge":      func() { u.Purge() },
		"Unlocked.Remove":     func() { u.Remove("a") },
		"Unlocked.Resize":     func() { u.Resize(4) },
		"Unlocked.ResizeCost": func() { u.ResizeCost(4) },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != unimplemented {
					t.Fatalf("panic = %v, want %q", r, unimplemented)
				}
			}()
			f()
		})
	}

	_, err := c.GetOrLoad(context.Background(), "a", func(context.Context, string) (int, error) { return 1, nil })
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("GetOrLoad: err = %v, want one matching errors.ErrUnsupported", err)
	}
}
