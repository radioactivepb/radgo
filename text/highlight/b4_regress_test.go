package highlight

import "testing"

func b4tokenize(t *testing.T, grammar string) {
	t.Helper()
	r := NewRegistry()
	if _, err := r.Add([]byte(grammar)); err != nil {
		t.Fatal(err)
	}
	g, err := r.Grammar("source.x")
	if err != nil {
		t.Fatal(err)
	}
	g.Tokenize("a\n")
}

// A rule that includes itself (directly, through $self or through a
// second rule) crashes the process in Grammar.collect.
func TestB4IncludeCycleSelf(t *testing.T) {
	b4tokenize(t, `{"scopeName":"source.x","patterns":[{"include":"$self"}]}`)
}

func TestB4IncludeCycleMutual(t *testing.T) {
	b4tokenize(t, `{"scopeName":"source.x","patterns":[{"include":"#a"}],"repository":{"a":{"patterns":[{"include":"#b"}]},"b":{"patterns":[{"include":"#a"},{"match":"a"}]}}}`)
}

// A capture whose patterns include $self re-tokenizes the captured text
// with the rule that captured it, forever.
func TestB4CaptureSelf(t *testing.T) {
	b4tokenize(t, `{"scopeName":"source.x","patterns":[{"match":"(a+)","captures":{"1":{"patterns":[{"include":"$self"}]}}}]}`)
}

// Two captures that both include $self must not branch exponentially.
func TestB4CaptureSelfTwice(t *testing.T) {
	b4tokenize(t, `{"scopeName":"source.x","patterns":[{"match":"((a+))","captures":{"1":{"patterns":[{"include":"$self"}]},"2":{"patterns":[{"include":"$self"}]}}}]}`)
}
