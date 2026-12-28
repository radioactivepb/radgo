package codec

// The inverse transforms in vector code. transforms_amd64.s and
// transforms_arm64.s hold them, which gen_transforms.go compiles from the Go
// versions in the packages of the decoders.

// Transform is a one-dimensional transform. It transforms as many columns of a
// block at once as Lanes says, from src to dst.
type Transform func(dst, src *int32)

// Inverse transforms the block of n x n coefficients in t: used rows of them
// with the transform rows, and then all columns with columns. t has the
// coefficients with rows and columns exchanged, and is zero afterwards. The
// result goes to u, by rows.
//
// It is only for processors where HaveTransforms is true.
func Inverse(t, u []int32, n, used int, rows, columns Transform) {
	t, u = t[:n*n], u[:n*n]
	lanes := min(Lanes, n)
	for i := 0; i < used; i += lanes {
		rows(&u[i], &t[i])
	}
	clear(t)
	for i := 0; i < used; i += lanes {
		for j := 0; j < n; j += lanes {
			transpose(&t[i*n+j], &u[j*n+i], 4*n, lanes)
		}
	}
	for i := 0; i < n; i += lanes {
		columns(&u[i], &t[i])
	}
	clear(t)
}

// AddSamples adds the n x n numbers of res, shifted down with rounding, to
// samples from 0 to hi.
func AddSamples(dst []uint16, stride int, res []int32, n int, shift uint, hi int) {
	_, _ = dst[(n-1)*stride+n-1], res[n*n-1]
	addSamples(&dst[0], 2*stride, &res[0], n, 1<<shift>>1, int(shift), hi)
}

// PutBytes sets 8 x 8 samples to the numbers of res.
func PutBytes(dst []byte, stride int, res *[64]int32) {
	_ = dst[7*stride+7]
	putBytes(&dst[0], stride, &res[0])
}

// AddBytes adds the numbers of res to 8 x 8 samples.
func AddBytes(dst []byte, stride int, res *[64]int32) {
	_ = dst[7*stride+7]
	addBytes(&dst[0], stride, &res[0])
}

// VP8Residual adds the inverse transform of the 16 coefficients of a block of
// VP8 to its samples.
func VP8Residual(dst []uint16, stride int, coefs *[16]int16) {
	_ = dst[3*stride+3]
	vp8Residual(&dst[0], 2*stride, &coefs[0])
}

// AddDC adds dc to the samples of a block of n by n, all of 8 bits. n is a
// multiple of four.
func AddDC(dst []uint16, stride, n int, dc int32) {
	const ones = 0x0001_0001_0001_0001
	// Four samples at once, 256 higher so that no sum is below zero.
	d := uint64(256+max(-255, min(255, dc))) * ones
	for y := range n {
		row := dst[y*stride:][:n]
		for ; len(row) >= 4; row = row[4:] {
			v := d + (uint64(row[0]) | uint64(row[1])<<16 | uint64(row[2])<<32 | uint64(row[3])<<48)
			// 0 below 256, the low byte below 512, and 255 from there on.
			v = v&(v>>8&ones*255) | v>>9&ones*255
			row[0], row[1], row[2], row[3] = uint16(v), uint16(v>>16), uint16(v>>32), uint16(v>>48)
		}
	}
}
