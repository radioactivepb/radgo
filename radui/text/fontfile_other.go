//go:build !darwin && !linux && !windows

package text

import (
	"errors"
	"os"
)

func systemFile(string) bool { return false }

func mapOpen(*os.File, int) ([]byte, error) { return nil, errors.ErrUnsupported }
