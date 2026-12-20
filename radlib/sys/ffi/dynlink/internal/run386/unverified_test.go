//go:build linux && 386 && !dynlink386 && ffi_unverified_go

package run386_test

func init() { extraTags = append(extraTags, "ffi_unverified_go") }
