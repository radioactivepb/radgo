//go:build !amd64 && !arm64

package opus

func butterflies(y, x, turn []complex64, radix, done, left int) {
	butterfliesGo(y, x, turn, radix, done, left)
}
