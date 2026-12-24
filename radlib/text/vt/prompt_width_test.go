package vt

import (
	"fmt"
	"testing"
)

// A line editor (zsh, readline) adds up wcwidth for every character it
// draws and moves the cursor back by that count. This is what zsh sent
// when an autosuggestion with skin tone emoji appeared after the first
// typed letter: the suggestion, then the cursor back to just after the
// letter. glibc's wcwidth gives 2 to an emoji and 2 to a skin tone.
const (
	editorPrompt = "alice@alpha ~ $ "
	suggestion   = "rintf '\U0001F44D\U0001F3FB\U0001F44D\U0001F3FC\U0001F44D\U0001F3FE\U0001F44B\U0001F3FD|'"
	// 7 + 4 thumbs/waves of 2 + 4 skin tones of 2 + 2
	suggestionWcwidth = 7 + 8 + 8 + 2
)

// With the mode the shell integration sets at the prompt (2027 off), the
// cursor ends just after the typed letter. With mode 2027 on it used to
// end 8 cells to the left, inside the prompt, and the next key overwrote
// the prompt.
func TestLineEditorCursorAfterSkinTones(t *testing.T) {
	s, _ := newTest(96, 6)
	s.SetGraphemeDefault(true)
	// precmd: restore, save, wcwidth counting.
	feed(s, "\x1b[?2027r\x1b[?2027s\x1b[?2027l")
	feed(s, editorPrompt+"p"+suggestion+fmt.Sprintf("\x1b[%dD", suggestionWcwidth))
	if x, y := s.Cursor(); x != len(editorPrompt)+1 || y != 0 {
		t.Errorf("cursor at %d,%d, want %d,0", x, y, len(editorPrompt)+1)
	}
	// preexec: the command runs with the configured mode again.
	feed(s, "\x1b[?2027r\r\n\U0001F44D\U0001F3FB")
	if x, _ := s.Cursor(); x != 2 {
		t.Errorf("after the prompt a skin tone emoji moved the cursor %d cells, want 2", x)
	}
}

// A prompt that runs no command saves again at the next prompt: the
// restore before the save keeps the first saved state, not "off".
func TestPromptModeSurvivesEmptyPrompts(t *testing.T) {
	s, _ := newTest(20, 4)
	s.SetGraphemeDefault(true)
	for range 3 {
		feed(s, "\x1b[?2027r\x1b[?2027s\x1b[?2027l")
		if s.modes.GraphemeCluster {
			t.Fatal("mode 2027 on at the prompt")
		}
	}
	feed(s, "\x1b[?2027r")
	if !s.modes.GraphemeCluster {
		t.Error("mode 2027 not restored for the command")
	}
}

// Changing [shell] grapheme_width while a shell waits at its prompt
// changes what the next command gets.
func TestGraphemeDefaultChangesSavedMode(t *testing.T) {
	s, _ := newTest(20, 4)
	s.SetGraphemeDefault(true)
	feed(s, "\x1b[?2027r\x1b[?2027s\x1b[?2027l")
	s.SetGraphemeDefault(false)
	feed(s, "\x1b[?2027r")
	if s.modes.GraphemeCluster {
		t.Error("the old default came back after the setting changed")
	}
	s.SetGraphemeDefault(true)
	if !s.modes.GraphemeCluster {
		t.Error("new default not applied")
	}
}
