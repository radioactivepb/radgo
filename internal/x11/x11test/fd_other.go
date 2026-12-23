//go:build !unix

package x11test

func parseFDs(oob []byte) []int { return nil }

func closeFD(fd int) {}
