//go:build !amd64 && !arm64

package vorbis

func decouple(ms, as []float32) { decoupleBranches(ms, as) }
