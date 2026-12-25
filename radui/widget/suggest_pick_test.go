package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// OnSuggestion says which suggestion was picked, by the keyboard, the
// pointer or an assistive technology, and whether the field takes its
// text (#628).
func TestOnSuggestion(t *testing.T) {
	items := []Suggestion{{Text: "Width", Detail: "Bracket", Insert: "p1"}, {Text: "Width", Detail: "Plate", Insert: "p2"}}
	for _, how := range []string{"Enter", "click", "screen reader"} {
		for _, insert := range []bool{false, true} {
			var picked []Suggestion
			var changed []string
			f := NewTextField("")
			f.OnChange = func(s string) { changed = append(changed, s) }
			f.Suggest = func(string, int) []Suggestion { return items }
			f.OnSuggestion = func(s Suggestion) bool {
				if f.suggestOpen() {
					t.Error("the list is still open in OnSuggestion")
				}
				picked = append(picked, s)
				return insert
			}
			r, _ := newTestRoot(t, 400, 600, Column(f))
			f.Focus()
			typeText(r, "wi")
			r.Frame()
			if !f.suggestOpen() {
				t.Fatal("no suggestions")
			}
			if len(picked) != 0 {
				t.Errorf("%s: called while typing: %v", how, picked)
			}
			changed = nil
			switch how {
			case "Enter":
				press(r, window.KeyDown, 0)
				press(r, window.KeyDown, 0)
				press(r, window.KeyEnter, 0)
			case "click":
				p := f.sug.pop
				pr := p.WindowRect()
				click(r, pr.X+20, pr.Y+suggestPad+1.5*p.rowH())
			default:
				if !f.accessSuggestRequest(suggestKey+1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
					t.Fatal("request refused")
				}
			}
			if len(picked) != 1 || picked[0] != items[1] {
				t.Fatalf("%s, insert %v: picked %v, want the second", how, insert, picked)
			}
			want, calls := "wi", 0
			if insert {
				want, calls = "p2", 1
			}
			if f.Text() != want || len(changed) != calls {
				t.Errorf("%s, insert %v: text %q, OnChange %q, want text %q and %d calls", how, insert, f.Text(), changed, want, calls)
			}
			if f.suggestOpen() {
				t.Errorf("%s, insert %v: the list is open again", how, insert)
			}
		}
	}
}

// OnSuggestion may change the field, or take it away, before the field
// puts the suggestion in.
func TestOnSuggestionChangesField(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(f *TextField, col *Flex)
		want string
	}{
		{"sets the text", func(f *TextField, _ *Flex) { f.SetText("") }, "width"},
		{"makes it read only", func(f *TextField, _ *Flex) { f.SetReadOnly(true) }, "wi"},
		{"removes it", func(f *TextField, col *Flex) { col.Remove(f) }, "width"},
	} {
		f := NewTextField("")
		f.Suggest = func(string, int) []Suggestion { return []Suggestion{{Text: "width"}} }
		col := Column(f)
		r, _ := newTestRoot(t, 400, 600, col)
		f.Focus()
		typeText(r, "wi")
		r.Frame()
		f.OnSuggestion = func(Suggestion) bool { tc.do(f, col); return true }
		press(r, window.KeyDown, 0)
		press(r, window.KeyEnter, 0)
		r.Frame()
		if f.Text() != tc.want {
			t.Errorf("%s: text %q, want %q", tc.name, f.Text(), tc.want)
		}
	}
}

// A list OnSuggestion opens again closes when the field then takes the
// suggestion, whose ranges would be of the old text; it stays when the
// field takes nothing, such as to look into a folder.
func TestOnSuggestionReopens(t *testing.T) {
	for _, insert := range []bool{false, true} {
		f := NewTextField("")
		f.Suggest = func(string, int) []Suggestion { return []Suggestion{{Text: "width"}} }
		r, _ := newTestRoot(t, 400, 600, Column(f))
		f.Focus()
		typeText(r, "wi")
		r.Frame()
		f.OnSuggestion = func(Suggestion) bool { f.querySuggest(); return insert }
		press(r, window.KeyDown, 0)
		press(r, window.KeyEnter, 0)
		if f.suggestOpen() == insert {
			t.Errorf("insert %v: list open %v", insert, f.suggestOpen())
		}
	}
}
