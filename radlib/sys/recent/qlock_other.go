//go:build !unix

package recent

import "context"

// lockKDE: there is no KDE writer to share the file with here.
func lockKDE(context.Context, string) (func(), error) { return func() {}, nil }
