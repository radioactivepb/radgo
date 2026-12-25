// Package nsevent passes NSEvents from the event loop of radui's macOS
// windows to the radlib packages that get their news that way, so that
// neither has to import the other (#596). On other systems nothing adds a
// taker and nothing is passed.
package nsevent

import "sync"

// A taker is what Add added; the pointer tells takers apart.
type taker struct{ take func(event uintptr) bool }

var (
	mu     sync.Mutex
	takers []*taker // never changed in place: Pass reads it unlocked
)

// Add has Pass call take with each event, until remove is called.
func Add(take func(event uintptr) bool) (remove func()) {
	t := &taker{take}
	mu.Lock()
	defer mu.Unlock()
	takers = append(takers[:len(takers):len(takers)], t)
	return func() {
		mu.Lock()
		defer mu.Unlock()
		for i := range takers {
			if takers[i] == t {
				takers = append(takers[:i:i], takers[i+1:]...)
				return
			}
		}
	}
}

// Pass gives the NSEvent to the takers until one of them says that it was
// its own. Call it on the thread that runs the event loop.
func Pass(event uintptr) {
	mu.Lock()
	all := takers
	mu.Unlock()
	for _, t := range all {
		if t.take(event) {
			return
		}
	}
}
