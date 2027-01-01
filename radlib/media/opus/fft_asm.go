//go:build amd64 || arm64

package opus

// butterflies is butterfliesGo for a done that is a multiple of 4.
func butterflies(y, x, turn []complex64, radix, done, left int) {
	// The kernels do not check their indexes, so this does, once.
	n := radix * done * left
	_, _, _ = y[n-1], x[n-1], turn[(radix-1)*left-1]
	switch radix {
	case 2:
		butterfly2(&y[0], &x[0], &turn[0], done, left)
	case 3:
		butterfly3(&y[0], &x[0], &turn[0], done, left)
	case 4:
		butterfly4(&y[0], &x[0], &turn[0], done, left)
	case 5:
		butterfly5(&y[0], &x[0], &turn[0], done, left)
	}
}

//go:noescape
func butterfly2(y, x, turn *complex64, done, left int)

//go:noescape
func butterfly3(y, x, turn *complex64, done, left int)

//go:noescape
func butterfly4(y, x, turn *complex64, done, left int)

//go:noescape
func butterfly5(y, x, turn *complex64, done, left int)
