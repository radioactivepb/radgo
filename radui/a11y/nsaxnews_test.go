package a11y

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// A field's description is said once the typing pauses, again if the typing
// went on over it, and not for each letter.
func TestFieldNews(t *testing.T) {
	type step struct {
		ms         int    // since the start
		focus      uint64 // 2 is the field
		text, desc string
	}
	for _, c := range []struct {
		what  string
		steps []step
		want  []string
	}{
		{"typed fast", []step{{0, 2, "n", "New Tab"}, {150, 2, "ne", "New Tab"}, {300, 2, "new", "New Tab"}}, []string{"700 New Tab"}},
		{"typed slowly", []step{{0, 2, "n", "New Tab"}, {600, 2, "ne", "New Tab"}, {1200, 2, "new", "New Tab"}},
			[]string{"400 New Tab", "1000 New Tab", "1600 New Tab"}},
		{"typed on after it was heard", []step{{0, 2, "n", "New Tab"}, {5000, 2, "ne", "New Tab"}}, []string{"400 New Tab"}},
		{"another match", []step{{0, 2, "n", "New Tab"}, {600, 2, "nx", "No match"}}, []string{"400 New Tab", "1000 No match"}},
		{"gone before it was said", []step{{0, 2, "n", "New Tab"}, {100, 2, "", ""}}, nil},
		{"left before it was said", []step{{0, 2, "n", "New Tab"}, {100, 3, "n", "New Tab"}, {200, 2, "n", "New Tab"}}, nil},
		{"help that stays", []step{{0, 2, "a", "Your address"}}, []string{"400 Your address"}},
	} {
		start := time.Now()
		at := func(ms int) time.Time { return start.Add(time.Duration(ms) * time.Millisecond) }
		var f fieldNews
		var got []string
		show := func(s step) {
			f.update(1, &Tree{Root: 1, Focus: s.focus, Nodes: map[uint64]*Node{
				1: {ID: 1, Role: RoleWindow, States: Active, Children: []uint64{2, 3}},
				2: {ID: 2, Role: RoleTextField, Name: "Search", Description: s.desc, Text: &Text{Value: s.text}},
				3: {ID: 3, Role: RoleListItem, Name: "New Tab", Description: "Cmd+T"},
			}}, at(s.ms))
		}
		show(step{0, 2, "", ""})
		i := 0
		for ms := 0; ms < 10000; ms += 50 {
			for ; i < len(c.steps) && c.steps[i].ms <= ms; i++ {
				show(c.steps[i])
			}
			if s := f.say(at(ms)); s != "" {
				got = append(got, fmt.Sprint(ms, " ", s))
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}
