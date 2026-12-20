//go:build unix && !darwin && !linux

package trash

import "context"

// The BSDs have no Flatpak or Snap sandbox.
func sandboxed() bool { return false }

func movePortal(context.Context, string) error { return ErrUnsupported }

// renameNoReplace is not offered here; the caller uses os.Rename.
func renameNoReplace(string, string) (bool, error) { return false, nil }
