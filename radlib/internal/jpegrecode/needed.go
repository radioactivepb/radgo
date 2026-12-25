package jpegrecode

// Needed reports whether data is a JPEG with a scan of one component that
// image/jpeg cannot decode, though it is valid (#144). Such a scan restarts
// every so many blocks of its component, but image/jpeg counts the MCUs of the
// image, which hold several blocks of a component that is sampled more than
// once in them. And image/jpeg takes such a scan to have every block of the
// MCUs that starts inside the image, which is too many for some images when
// the component is sampled 2 of 4.
//
// It reads the headers only, so it can also say yes to a damaged file, or to
// one whose encoder counted the restart interval as image/jpeg does. Recode
// then fails, where image/jpeg may not.
func Needed(data []byte) bool {
	var w, h, hmax, vmax, ri int
	comps := map[byte][2]int{} // sampling factors by component
	for i := 2; i+4 <= len(data); {
		marker := data[i+1]
		if data[i] != 0xff || marker == 0 || marker >= 0xd0 && marker <= 0xd9 || marker == 0xff {
			i++ // coded data, a fill byte or a marker without a segment
			continue
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		seg := data[i+4 : min(len(data), max(i+4, i+2+n))]
		switch {
		case marker >= 0xc0 && marker <= 0xc2 && len(seg) >= 6 && len(seg) >= 6+3*int(seg[5]):
			h, w = int(seg[1])<<8|int(seg[2]), int(seg[3])<<8|int(seg[4])
			// image/jpeg ignores the factors of a single component.
			for c := 0; c < int(seg[5]) && seg[5] > 1; c++ {
				hv := seg[7+3*c]
				f := [2]int{int(hv >> 4), int(hv & 15)}
				comps[seg[6+3*c]] = f
				hmax, vmax = max(hmax, f[0]), max(vmax, f[1])
			}
		case marker == 0xdd && len(seg) >= 2:
			ri = int(seg[0])<<8 | int(seg[1])
		case marker == 0xda && len(seg) >= 2 && seg[0] == 1:
			if f := comps[seg[1]]; f[0] > 0 && f[1] > 0 {
				blocks := func(size, s, smax int) int { return ((size*s+smax-1)/smax + 7) / 8 }
				bw, bh := blocks(w, f[0], hmax), blocks(h, f[1], vmax)
				mcus := func(size, smax int) int { return (size + 8*smax - 1) / (8 * smax) }
				if ri > 0 && f[0]*f[1] > 1 && ri < bw*bh ||
					min(mcus(w, hmax)*f[0], blocks(w, 1, 1)) != bw ||
					min(mcus(h, vmax)*f[1], blocks(h, 1, 1)) != bh {
					return true
				}
			}
		}
		i += 2 + max(n, 2)
	}
	return false
}
