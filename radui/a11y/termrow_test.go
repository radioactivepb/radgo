package a11y

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// press adds the keys of s to t at now: \t is Tab, \r Enter, ^ any other key
// or a paste, and the rest letters.
func press(t *TypedKeys, s string, now time.Time) {
	for _, r := range s {
		switch r {
		case '\t':
			t.Tab()
		case '\r':
			t.Enter()
		case '^':
			t.Key()
		default:
			t.Text(string(r))
		}
		t.at = now
	}
}

// What is said of the cursor's row when the app tells of the keys. A step
// that starts with "!" is keys, "~" a pause, and the others are screens.
func TestTerminalRow(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps []string
		want  []string
	}{
		// Asked for with a key.
		{"completed", []string{"$ cd Doc|", "!\t", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed with what was typed", []string{"$ |", "!cd Doc\t", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed after a late letter", []string{"$ cd Do|", "!c\t", "$ cd Doc|", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed, and typed on", []string{"$ cd Doc|", "!\tx", "$ cd Documents/x|"}, []string{"Documents/x"}},
		{"completed in two updates", []string{"$ cd Doc|", "!\t", "$ cd Docum|", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed in another case", []string{"$ cd doc|", "!\t", "$ cd Documents/|"}, []string{"Documents/"}},
		{"only the path's last part", []string{"$ ls /usr/lo|", "!\t", "$ ls /usr/local/|"}, []string{"local/"}},
		{"one letter completed", []string{"$ cd Documents|", "!\t", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed in the first and only word", []string{"$ mak|", "!\t", "$ make |"}, []string{"make"}},
		{"the suggestion taken with Tab", []string{"$ cd Doc|uments/", "!\t", "$ cd Documents/|"}, []string{"Documents/"}},
		{"another suggestion follows", []string{"$ cd Doc|uments/", "!\t", "$ cd Documents/|work"}, []string{"Documents/"}},
		{"the next choice", []string{"$ cd Documents/|", "!\t", "$ cd Downloads/|"}, []string{"Downloads/"}},
		{"slow answer", []string{"$ cd Doc|", "!\t", "~", "~", "~", "$ cd Documents/|"}, []string{"Documents/"}},
		{"completed in a status row's terminal", []string{"$ cd Doc|\n\n[0] 10:00", "!\t", "$ cd Documents/|\n\n[0] 10:01"}, []string{"Documents/"}},
		{"nothing to complete", []string{"$ cd x|", "!\t", "$ cd x|"}, nil},
		{"recalled", []string{"$ |", "!^", "$ make test|"}, []string{"make test"}},
		{"another recalled", []string{"$ git add x|", "!^", "$ git commit|"}, []string{"commit"}},
		{"pasted", []string{"$ |", "!^", "$ echo hi|"}, []string{"echo hi"}},
		{"completed while output waits", []string{"$ a|", "$ a\nout\n$ |", "!l\t", "$ a\nout\n$ less|"}, []string{"out/$/less"}},

		// Typed: the reader echoes it.
		{"letters in one update", []string{"$ |", "!make test", "$ make test|"}, nil},
		{"letters late, in two", []string{"$ |", "!make test", "~", "$ mak|", "~", "$ make test|"}, nil},
		{"key repeat", []string{"$ x|", "!xxxxxxxx", "$ xxxxx|", "$ xxxxxxxxx|"}, nil},
		{"on an empty row", []string{"$ cat\n|", "!abc", "$ cat\nabc|"}, nil},
		{"into the next row", []string{"$ aa|\n", "!bcd", "$ aab\ncd|"}, nil},
		{"into the next row, scrolled", []string{"1\n2\n3\n$ aa|", "!bcd", "2\n3\n$ aab\ncd|"}, nil},
		{"with suggestions", []string{"$ |", "!gi", "$ gi|t commit", "!t ", "$ git |commit -m"}, nil},
		{"a suggestion drawn before the cursor is back", []string{"$ g|", "!i", "$ git commit|", "$ gi|t commit"}, nil},
		{"with the command's output", []string{"$ |", "!ls -l\r", "$ ls -l\nfile\n$ |"}, []string{"file/$"}},
		{"ahead of the prompt", []string{"$ a|", "!\rls", "$ a\nls|", "$ a\nout\n$ ls|"}, []string{"out/$ ls"}},
		{"stars that were typed", []string{"$ |", "!ls *", "$ ls *|", "!.go", "$ ls *.go|", "!*•#", "$ ls *.go*•#|"}, nil},
		{"erased", []string{"$ lsx|", "!^", "$ ls|", "!^", "$ l|"}, nil},
		{"the caret moves over a word", []string{"$ make |test", "!^", "$ make test|"}, nil},
		{"Tab in a form", []string{"[|a ] [b ]", "!\t", "[a ] [|b ]"}, nil},
		{"letters not in the record", []string{"$ |", "!^", "~", "~", "~", "$ a|", "~", "$ ab|", "~", "$ abc|"}, nil},

		// By itself.
		{"late", []string{"!\r", "Checking...|", "~", "Checking... ok|"}, []string{"ok"}},
		{"late, letter by letter", []string{"!\r", "Checking...|", "Checking... o|", "Checking... ok|"}, []string{"ok"}},
		{"late, then the prompt", []string{"!\r", "Checking...|", "Checking... ok|", "Checking... ok\n$ |"}, []string{"ok/$"}},
		{"late, after a letter not shown", []string{"!y", "Go? |", "~", "Go? sure|"}, []string{"sure"}},
		{"a percentage", []string{"!\r", "Load|", "~", "Load 10%|", "~", "Load 10% 20%|", "~", "Load 10% 20% 30%|", "~", "Load 10% 20% 30% done|"},
			[]string{"10%", "done"}},
		{"dots", []string{"!\r", "Load|", "~", "Load.|", "~", "Load..|", "~", "Load.....|"}, nil},
		{"a bar", []string{"!\r", "[#  ] 10%|", "~", "[## ] 60%|", "~", "[###] 99%|"}, nil},
		{"a bar, seen while it is wiped", []string{"!\r", "x\n[#  ] 1 MB|", "x\n|", "x\n[## ] 2 MB|", "~", "x\n|", "x\n[###] 3 MB|", "~", "x\n|", "x\n[###] 4 MB|"},
			[]string{"[## ] 2 MB"}},
		{"a spinner", []string{"!\r", "Work ||", "Work |", "Work /|", "~", "Work |", "Work -|", "~"}, nil},
		{"names that fly by", []string{"!\r", "x\nget a|", "x\n|", "x\nget b|", "x\n|", "x\nget c|", "x\n|", "x\nget dd|"}, []string{"get dd"}},
		{"asked after a bar", []string{"!\r", "x\n50%|", "~", "x\n|", "x\nPassword: |"}, []string{"Password:"}},

		// Full-screen programs.
		{"an editor's moves", []string{"a|b cd\n~\n1,1", "!w", "ab |cd\n~\n1,4", "!^", "ab c|d\n~\n1,5"}, nil},
		{"typed in an editor", []string{"a\nb|\n~\n2,1", "!cde", "a\nbcde|\n~\n2,4"}, nil},
		{"an editor scrolls sideways", []string{"abcdef|\n~", "!^", "$defgh|\n~"}, nil},
		{"a clock at the caret", []string{"!^", "~", "~", "~", "top 10:00|\nx", "~", "top 10:01|\nx"}, nil},
	} {
		for _, latest := range []bool{false, true} {
			r := newSpeechRun(latest)
			var keys TypedKeys
			for _, s := range c.steps {
				if s == "~" {
					r.wait(time.Second)
				} else if k, ok := strings.CutPrefix(s, "!"); ok {
					press(&keys, k, r.now)
				} else {
					i := strings.LastIndex(s, "|")
					if strings.Contains(c.name, "sugg") || i < 0 {
						i = strings.Index(s, "|")
					}
					r.show(termTree(&Text{Value: s[:i] + s[i+1:], Caret: i, Typed: keys}))
				}
			}
			if got := r.take(); !reflect.DeepEqual(got, c.want) && !(latest && strings.Join(got, "/") == strings.Join(c.want, "/")) {
				t.Errorf("%s (latest %v): said %q, want %q", c.name, latest, got, c.want)
			}
		}
	}
}

// What is typed is never said, however it is cut into updates; a password
// that doesn't show leaves no more than a count.
func TestTerminalRowTyping(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	const text = "git commit -m 'two words' é日 /usr/lib *.go ** #1 •·"
	runes := []rune(text)
	for range 3000 {
		r := newSpeechRun(rng.Intn(2) == 0)
		var keys TypedKeys
		r.show(termTree(textAt("x\n$|")))
		sent, shown := 0, 0
		for shown < len(runes) {
			n := min(len(runes)-sent, rng.Intn(5))
			press(&keys, string(runes[sent:sent+n]), r.now)
			sent += n
			shown += rng.Intn(sent - shown + 1)
			// A terminal's text leaves blanks before the cursor out.
			row := strings.TrimRight("$ "+string(runes[:shown]), " ")
			after := ""
			if rng.Intn(2) == 0 {
				after = " suggested"
			}
			r.show(termTree(&Text{Value: "x\n" + row + after, Caret: 2 + len(row), Typed: keys}))
			r.wait(time.Duration(rng.Intn(300)) * time.Millisecond)
		}
		if got := r.take(); got != nil {
			t.Fatalf("said %q", got)
		}
	}
}

// What shows for the letters of a password is said on Windows, where that
// stops Narrator's own echo of the letters (#613). VoiceOver has none.
func TestTerminalHiddenLetters(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps []string
		want  []string
	}{
		{"one by one", []string{"Password: |", "!z", "Password: *|", "!q", "Password: **|"}, []string{"*", "*"}},
		{"at once", []string{"Password: |", "!abc", "Password: ***|"}, []string{"***"}},
		{"in two", []string{"Password: |", "!abc", "Password: **|", "Password: ***|"}, []string{"**", "*"}},
		{"dots", []string{"PIN |", "!1", "PIN •|", "!2", "PIN ••|"}, []string{"•", "•"}},
		{"a star among them", []string{"Password: |", "!a*b", "Password: ***|"}, []string{"***"}},
		{"stars shown as dots", []string{"PIN |", "!*", "PIN •|"}, []string{"•"}},
		{"in a box", []string{"[|    ]", "!a", "[*|   ]", "!b", "[**|  ]"}, []string{"*", "*"}},
		{"on an empty row", []string{"PIN?\n|", "!1", "PIN?\n*|"}, []string{"*"}},
		{"into the next row", []string{"a\nPIN *|\n", "!1", "a\nPIN **\n|", "!22", "a\nPIN **\n**|"}, []string{"**"}},
		{"after output", []string{"x|", "!\r", "x\nPIN: |", "!1", "x\nPIN: *|"}, []string{"PIN:/*"}},
		{"before output", []string{"PIN: |", "!1", "PIN: *|", "!\r", "PIN: *\nok\n$ |"}, []string{"*", "ok/$"}},
		{"nothing shows", []string{"PIN: |", "!12", "PIN: |"}, nil},
	} {
		for _, latest := range []bool{false, true} {
			r := newSpeechRun(latest)
			var keys TypedKeys
			for _, s := range c.steps {
				if k, ok := strings.CutPrefix(s, "!"); ok {
					press(&keys, k, r.now)
				} else {
					i := strings.Index(s, "|")
					r.show(termTree(&Text{Value: s[:i] + s[i+1:], Caret: i, Typed: keys}))
				}
			}
			got := r.take()
			if latest {
				if s := strings.Join(got, ""); strings.ContainsAny(s, "*•") {
					t.Errorf("%s: said %q for VoiceOver", c.name, got)
				}
			} else if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: said %q, want %q", c.name, got, c.want)
			}
		}
	}
}

// It is said without a wait for more, or Narrator is through with the letter.
func TestTerminalHiddenLetterAtOnce(t *testing.T) {
	r := newSpeechRun(false)
	var keys TypedKeys
	r.show(termTree(&Text{Value: "Password: ", Caret: 10, Typed: keys}))
	press(&keys, "z", r.now)
	r.show(termTree(&Text{Value: "Password: *", Caret: 11, Typed: keys}))
	if at, ok := r.s.due(); !ok || at.After(r.now) {
		t.Errorf("due at %v, %v; want now, %v", at, ok, r.now)
	}
}
