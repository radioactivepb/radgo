//go:build darwin

package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The text reaches AppleScript unchanged, and is not in the arguments of
// the process.
func TestAppleScriptText(t *testing.T) {
	text := "a \"quote\" \\ back, caf\u00e9 \u2713 \U0001f600\nsecond line"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := runAppleScript(ctx, "return "+appleString(text))
	if got := strings.Join(cmd.Args[1:], " "); got != "-" {
		t.Errorf("arguments = %q", got)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(string(out), "\n"); got != text {
		t.Errorf("text = %q, want %q", got, text)
	}
}
