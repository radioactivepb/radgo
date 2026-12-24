//go:build !windows && !darwin

package text

import "os"

func systemLanguages() []string { return envLanguages(os.Getenv) }
