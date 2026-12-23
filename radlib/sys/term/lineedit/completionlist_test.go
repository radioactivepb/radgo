package lineedit

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// TestCompletionList pins the listing: equal columns read downwards, or a
// column of descriptions, cut before the last cell of the terminal.
func TestCompletionList(t *testing.T) {
	var many []Completion
	for i := range maxListed + 3 {
		many = append(many, Completion{Value: fmt.Sprintf("item%03d", i)})
	}
	tests := []struct {
		cs   []Completion
		cols int
		want string
	}{
		{[]Completion{{Value: "a"}, {Value: "bbb"}, {Value: "日本"}, {Value: "d"}, {Value: "e"}}, 20,
			"a     日本  e\nbbb   d\n"},
		{[]Completion{{Value: "abcdefgh"}, {Value: "b"}}, 6, "abc…\nb\n"},
		{[]Completion{{Value: "add", Description: "add a file"}, {Value: "rm"}, {Value: "commit", Description: "record it"}}, 16,
			"add     add a …\nrm\ncommit  record…\n"},
		{[]Completion{{Value: "averylongname", Description: "x"}}, 12, "averyl  x\n"},
		{[]Completion{{Value: "ab", Description: "cd"}}, 1, "…\n"},
	}
	for _, tt := range tests {
		if got := completionList(tt.cs, tt.cols, ansi.Runes); got != tt.want {
			t.Errorf("completionList(%v, %d) = %q, want %q", tt.cs, tt.cols, got, tt.want)
		}
	}
	if got := completionList(many, 80, ansi.Runes); !strings.HasSuffix(got, "\n(3 more)\n") {
		t.Errorf("no count of the rest: %q", got)
	}
}
