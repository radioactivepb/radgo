//go:build darwin

package autostart

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/encoding/plist"
)

type agent struct {
	Label            string   `plist:"Label"`
	ProgramArguments []string `plist:"ProgramArguments"`
	RunAtLoad        bool     `plist:"RunAtLoad"`
	ProcessType      string   `plist:"ProcessType,omitempty"`
}

func agentPath(id string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", id+".plist"), nil
}

// Enable starts the program at login from now on, through a launchd
// agent. macOS lists it under Login Items in System Settings.
func Enable(ctx context.Context, a App) error {
	if err := checkID(a.ID); err != nil {
		return err
	}
	cmd, err := a.command()
	if err != nil {
		return err
	}
	b, err := plist.Marshal(agent{Label: a.ID, ProgramArguments: cmd, RunAtLoad: true, ProcessType: "Interactive"}, plist.XML)
	if err != nil {
		return err
	}
	path, err := agentPath(a.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Disable removes the launchd agent.
func Disable(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	path, err := agentPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled reports whether the launchd agent is installed.
func Enabled(id string) (bool, error) {
	if err := checkID(id); err != nil {
		return false, err
	}
	path, err := agentPath(id)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var a agent
	if _, err := plist.Unmarshal(b, &a); err != nil {
		return false, nil
	}
	return a.RunAtLoad, nil
}
