//go:build !windows || (!amd64 && !arm64)

package main

import "errors"

func runNative() error { return errors.New("-mode native is only for Windows") }
