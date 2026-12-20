//go:build !windows

package notify

func unregister(string) error { return nil }
