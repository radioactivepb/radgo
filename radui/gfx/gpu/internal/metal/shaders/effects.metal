// effects.frag of package vulkan; common.metal goes before this file.

// The passes of blurs, shadows and colour filters, which do what gfx does
// on the CPU. A rectangle is drawn into a texture of its own, from the
// texture "image". The paint's words say which pass it is and what it
// reads; see effects.go in package paint, which has the same layout.

constexpr constant uint gather = 0, enlarge = 1; // and the colour matrices
constant uint mirrored = 1, alphaOnly = 2, tinted = 4, overInput = 8, keepClear = 16;

inline int number(const device uint *words, uint i) { return int(words[i]); }
inline int2 point(const device uint *words, uint i) { return int2(number(words, i), number(words, i + 1)); }

inline bool within(int2 p, int2 from, int2 to) {
	return all(p >= from) && all(p < to);
}

// What a pass reads, from the words: read once a pixel, not for each
// fetch.
struct Pass {
	uint bits;
	int pad;
	int2 from, to, shift, heldFrom, heldTo; // the texture's first is heldFrom
};

// reflected brings i, which is at least -pad, into [0, n), repeating the
// pixel at the edge. So neither side of % is negative.
inline int reflected(int i, int n, int pad) {
	int m = (i + 2 * n * (pad / (2 * n) + 1)) % (2 * n);
	return m < n ? m : 2 * n - 1 - m;
}

// source returns the pixel at q. The texture can be larger than what it
// holds, so q is checked against boxes and never against the texture.
inline uint4 source(texture2d<float, access::read> image, Pass pass, int2 q) {
	if ((pass.bits & mirrored) != 0) {
		if (!within(q, pass.from - pass.pad, pass.to + pass.pad)) return uint4(0);
		int2 n = pass.to - pass.from;
		q = pass.from + int2(reflected(q.x - pass.from.x, n.x, pass.pad), reflected(q.y - pass.from.y, n.y, pass.pad));
	} else if (!within(q, pass.from, pass.to)) {
		return uint4(0);
	}
	q -= pass.shift; // a shadow's offset
	if (!within(q, pass.heldFrom, pass.heldTo)) return uint4(0);
	uint4 c = fetch(image, q - pass.heldFrom);
	return (pass.bits & alphaOnly) != 0 ? c.aaaa : c;
}

// gathered averages a block of pixels, or convolves a row or column of
// them with the weights, which are whole numbers that add up to 1<<24.
inline uint4 gathered(const device uint *words, texture2d<float, access::read> image, Pass pass, uint p, int2 q) {
	int f = number(words, p + 15), taps = number(words, p + 16);
	uint4 sum = uint4(0);
	if (taps > 0) {
		int2 dir = point(words, p + 17);
		uint weight = p + 21;
		q -= dir * (taps / 2);
		// The taps from a to z fall on what is held, inside the domain, and
		// need no checks. Only a mirrored edge has something beyond them.
		int2 lo = max(pass.from, pass.heldFrom + pass.shift), hi = min(pass.to, pass.heldTo + pass.shift);
		int a = 0, z = 0;
		if (within(q * (1 - dir), lo * (1 - dir), hi * (1 - dir) + dir)) {
			int2 near = (lo - q) * dir, far = (hi - q) * dir;
			a = clamp(near.x + near.y, 0, taps);
			z = clamp(far.x + far.y, a, taps);
		}
		int2 start = q - pass.shift - pass.heldFrom;
		for (int i = a; i < z; i++) sum += fetch(image, start + dir * i) * words[weight + uint(i)];
		if ((pass.bits & mirrored) != 0) {
			for (int i = 0; i < taps; i++) {
				if (i == a) i = z;
				if (i < taps) sum += source(image, pass, q + dir * i) * words[weight + uint(i)];
			}
		}
		if ((pass.bits & alphaOnly) != 0) sum = sum.aaaa;
		return (sum + (1u << 23)) >> 24;
	}
	q = point(words, p + 19) + q * f;
	for (int y = 0; y < f; y++)
		for (int x = 0; x < f; x++) sum += source(image, pass, q + int2(x, y));
	uint n = uint(f * f);
	return (sum + n / 2) / n;
}

// enlarged scales what was gathered back up, bilinearly with 8-bit
// weights, as blurPix does. Then it may colour a shadow and put the
// input on it.
inline uint4 enlarged(const device uint *words, texture2d<float, access::read> image,
	texture2d<float, access::read> below, Pass pass, uint p, int2 q) {
	int f = number(words, p + 15);
	int2 t = 2 * (q - point(words, p + 16)) + 1 - f;
	int2 i = (t + 65536 * f) / (2 * f) - 32768; // rounded down
	uint2 w = uint2(t - 2 * f * i) * uint(128 / f);
	uint4 c;
	if (f == 1) {
		c = source(image, pass, i);
	} else {
		uint4 top = source(image, pass, i) * (256 - w.x) + source(image, pass, i + int2(1, 0)) * w.x;
		uint4 bottom = source(image, pass, i + int2(0, 1)) * (256 - w.x) + source(image, pass, i + 1) * w.x;
		c = (top * (256 - w.y) + bottom * w.y + 32768) >> 16;
	}
	if ((pass.bits & tinted) == 0) return c;
	uint colour = words[p + 18];
	c = scale(uint4(colour >> 16, colour >> 8, colour, colour >> 24) & 255u, c.a);
	if ((pass.bits & overInput) != 0 && within(q, point(words, p + 19), point(words, p + 21))) {
		uint4 d = fetch(below, q - point(words, p + 19));
		c = d + scale(c, 255 - d.a);
	}
	return c;
}

// filtered runs the colour matrices on unpremultiplied values, clamping
// after each, as applyMatrices does.
inline uint4 filtered(const device uint *words, texture2d<float, access::read> image, Pass pass, uint p, int2 q) {
	uint4 c = source(image, pass, q);
	if (c.a == 0 && (pass.bits & keepClear) != 0) return uint4(0);
	float4 v = float4(0);
	if (c.a != 0) {
		float a = float(c.a) / 255;
		v = float4(float3(c.rgb) / 255 / a, a);
	}
	int n = number(words, p + 15);
	for (int k = 0; k < n; k++) {
		float4 r;
		for (int row = 0; row < 4; row++) {
			uint m = p + 16 + uint(20 * k + 5 * row);
			float x = as_type<float>(words[m]) * v.r + as_type<float>(words[m + 1]) * v.g +
				as_type<float>(words[m + 2]) * v.b + as_type<float>(words[m + 3]) * v.a + as_type<float>(words[m + 4]);
			r[row] = x > 0 ? min(x, 1.0f) : 0.0f;
		}
		v = r;
	}
	return uint4(float4(v.rgb * v.a, v.a) * 255 + 0.5f);
}

fragment float4 effects(Corner in [[stage_in]], const device uint *words [[buffer(0)]],
	texture2d<float, access::read> image [[texture(4)]], texture2d<float, access::read> below [[texture(5)]]) {
	uint p = in.data.z;
	int2 q = int2(in.position.xy) + point(words, p + 2);
	Pass pass;
	pass.bits = words[p + 1];
	pass.from = point(words, p + 4), pass.to = point(words, p + 6);
	pass.heldFrom = point(words, p + 8), pass.heldTo = point(words, p + 10);
	pass.shift = point(words, p + 12);
	pass.pad = number(words, p + 14);
	uint4 c;
	switch (words[p]) {
	case gather: c = gathered(words, image, pass, p, q); break;
	case enlarge: c = enlarged(words, image, below, pass, p, q); break;
	default: c = filtered(words, image, pass, p, q);
	}
	return float4(c) / 255;
}
