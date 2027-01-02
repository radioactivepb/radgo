package fswatch

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestDebounceSave: a save through a temporary name is a Create of a new
// file and a Write of one that was there, and files swapped through one
// are renames, with the system's notifications and with polling.
func TestDebounceSave(t *testing.T) {
	for name, every := range map[string]time.Duration{"native": 0, "poll": 20 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := func(n string) string { return filepath.Join(dir, n) }
			write := func(n, text string) {
				t.Helper()
				if err := os.WriteFile(p(n), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write("old", "1")
			write("a", "a")
			write("b", "bb")
			w := newW(t, &Options{Debounce: 500 * time.Millisecond, PollInterval: every})
			if err := w.Add(dir); err != nil {
				t.Fatal(err)
			}
			// burst does one thing and returns what is reported
			// about it: all that comes until nothing has for well
			// over the quiet period.
			burst := func(f func()) []Event {
				t.Helper()
				f()
				return drain(t, w, 1500*time.Millisecond)
			}
			save := func(n string) {
				write(n+".tmp", "saved "+n)
				mustRename(t, p(n+".tmp"), p(n))
			}
			check := func(what string, got []Event, want ...Event) {
				t.Helper()
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: got %v, want %v", what, got, want)
				}
			}
			check("new file", burst(func() { save("new") }), Event{Name: p("new"), Op: Create})
			check("saved again", burst(func() { save("new") }), Event{Name: p("new"), Op: Write})
			check("file there before the watch", burst(func() { save("old") }), Event{Name: p("old"), Op: Write})
			got := burst(func() {
				mustRename(t, p("a"), p("t"))
				mustRename(t, p("b"), p("a"))
				mustRename(t, p("t"), p("b"))
			})
			// Which of the two is named first is not fixed.
			if len(got) == 4 {
				slices.SortStableFunc(got, func(x, y Event) int {
					if x.Op != y.Op {
						return 0
					}
					return strings.Compare(x.Name, y.Name)
				})
			}
			check("swap", got,
				Event{Name: p("a"), Op: Rename}, Event{Name: p("b"), Op: Rename},
				Event{Name: p("a"), Op: Create, From: p("b")}, Event{Name: p("b"), Op: Create, From: p("a")})
		})
	}
}
