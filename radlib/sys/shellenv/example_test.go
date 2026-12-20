package shellenv_test

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/shellenv"
)

// Find git where the user's terminal would, even when the program was
// started from the macOS Dock with a minimal PATH.
func ExampleLookPath() {
	ctx := context.Background()
	git, err := shellenv.LookPath(ctx, "git")
	if err != nil {
		fmt.Println("git is not installed")
		return
	}
	cmd := exec.CommandContext(ctx, git, "status", "--short")
	cmd.Env, _ = shellenv.Environ(ctx) // the shell's PATH for git's own helpers too
	out, err := cmd.Output()
	fmt.Println(string(out), err)
}

// Start a terminal's shell, or a build, with the user's full environment.
// On failure Environ still returns the process's own environment.
func ExampleEnviron() {
	ctx := context.Background()
	env, err := shellenv.Environ(ctx)
	if err != nil {
		fmt.Println("using the inherited environment:", err)
	}
	cmd := exec.CommandContext(ctx, "make")
	cmd.Env = env
	_ = cmd.Run()
}

// Ask a specific shell, with a tighter time limit and no cache.
func ExampleLoad() {
	env, err := shellenv.Load(context.Background(), &shellenv.Options{
		Shell:   "/bin/zsh",
		Timeout: 2 * time.Second,
	})
	fmt.Println(len(env), err)
}
