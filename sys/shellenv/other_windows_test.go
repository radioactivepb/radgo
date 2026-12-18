//go:build windows

package shellenv

import (
	"context"
	"os"
	"slices"
	"testing"
)

func TestShellenvWindowsPassThrough(t *testing.T) {
	env, err := Load(context.Background(), nil)
	if err != nil || !slices.Equal(env, os.Environ()) {
		t.Errorf("Load = %d entries, %v; want os.Environ", len(env), err)
	}
}
