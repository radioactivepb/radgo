//go:build !windows || (!amd64 && !arm64)

package main

import "errors"

func drive(exe, out string, steps []step) error {
	return errors.New("only for Windows; -list prints the steps to do by hand")
}
