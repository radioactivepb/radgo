// paint.frag of package vulkan; common.metal goes before this file.

// Positions in images and along linear gradients are 64-bit numbers with 32
// bits after the point, high word first. The CPU has them as float64; in
// float32 a hard edge between two colours could land on the next pixel.
inline uint2 times(uint2 a, int n) {
	uint hi = mulhi(a.y, uint(n)), lo = a.y * uint(n);
	if (n < 0) hi -= a.y;
	return uint2(hi + a.x * uint(n), lo);
}

inline uint2 add(uint2 a, uint2 b) {
	uint lo = a.y + b.y, carry = lo < a.y ? 1u : 0u;
	return uint2(a.x + b.x + carry, lo);
}

inline uint2 wordPair(const device uint *words, uint i) { return uint2(words[i], words[i + 1]); }

// onCanvas returns the pixel's place on the canvas, for a paint at p. A
// layer is a part of it. Paints count from the canvas's corner, so that a
// pixel comes out the same in any layer. (GLSL calls this device, which
// here is a keyword.)
inline int2 onCanvas(const device uint *words, Pixel px, uint p) {
	uint v = words[p];
	return px.position + int2(int(v << 16) >> 16, int(v) >> 16);
}

// position returns a*x + b*y + c for the middle of the pixel, where words[i]
// has a/2, b/2 and c.
inline uint2 position(const device uint *words, uint i, int2 at) {
	int2 n = 2 * at + 1;
	return add(add(times(wordPair(words, i), n.x), times(wordPair(words, i + 2), n.y)), wordPair(words, i + 4));
}

constant uint bayer[16] = { 8, 136, 40, 168, 200, 72, 232, 104, 56, 184, 24, 152, 248, 120, 216, 88 };

// Bits of a gradient's kind.
constexpr constant uint spreadMask = 3, repeat = 1, reflect_ = 2, dithered = 4, oneRoot = 8;

// colour returns the colour at entry i of a gradient's table.
inline uint4 colour(const device uint *words, uint table, uint kind, uint i, int2 at) {
	i = min(i, 1023u); // whatever a number that is none became
	if ((kind & dithered) == 0) {
		uint c = words[table + i];
		return uint4(c >> 16, c >> 8, c, c >> 24) & 255u;
	}
	uint threshold = bayer[(at.y & 3) * 4 + (at.x & 3)];
	uint bg = words[table + 2 * i], ra = words[table + 2 * i + 1];
	uint4 v = (uint4(ra & 0xffffu, bg >> 16, bg & 0xffffu, ra >> 16) + threshold) >> 8;
	v.a = min(v.a, 255u);
	v.rgb = min(v.rgb, v.aaa);
	return v;
}

// spread returns the table's entry for t, or -1 for none.
inline int spread(float t, uint kind) {
	switch (kind & spreadMask) {
	case repeat:
		if (!(abs(t) < 1e30f)) return -1;
		t -= floor(t);
		break;
	case reflect_:
		if (!(abs(t) < 1e30f)) return -1;
		t = abs(t);
		t -= 2 * floor(t / 2);
		if (t > 1) t = 2 - t;
		break;
	}
	// GLSL leaves open what clamp and the conversion make of no number. A
	// Surface paints nothing then.
	if (isnan(t)) return -1;
	return int(clamp(t, 0.0f, 1.0f) * 1023 + 0.5f);
}

inline uint4 linear(const device uint *words, Pixel px, uint p) {
	int2 at = onCanvas(words, px, p);
	uint kind = words[p + 1], table = words[p + 2];
	uint2 t = position(words, p + 3, at);
	uint2 i = 0;
	switch (kind & spreadMask) {
	case repeat:
		i = add(times(uint2(0, t.y), 1023), uint2(0, 0x80000000u));
		break;
	case reflect_:
		if (int(t.x) < 0) t = add(~t, uint2(0, 1)); // -t
		i = times(uint2(0, t.y), 1023);
		if ((t.x & 1) != 0) i = add(uint2(1023, 0), add(~i, uint2(0, 1)));
		i = add(i, uint2(0, 0x80000000u));
		break;
	default: // the table's entry, not t
		i.x = uint(clamp(int(t.x), 0, 1023));
	}
	return colour(words, table, kind, i.x, at);
}

inline float number(const device uint *words, uint i) { return as_type<float>(words[i]); }

// offset returns the middle of the pixel under the transform at words[i].
inline float2 offset(const device uint *words, uint i, int2 at) {
	float2 p = float2(at) + 0.5f;
	return float2(number(words, i), number(words, i + 1)) * p.x + float2(number(words, i + 2), number(words, i + 3)) * p.y +
		float2(number(words, i + 4), number(words, i + 5));
}

// The two-circle gradient; see radialPainter in gfx.
inline uint4 radial(const device uint *words, Pixel px, uint p) {
	int2 at = onCanvas(words, px, p);
	uint kind = words[p + 1], table = words[p + 2];
	float2 q = offset(words, p + 3, at);
	float2 cd = float2(number(words, p + 9), number(words, p + 10));
	float r0 = number(words, p + 11), dr = number(words, p + 12), a = number(words, p + 13);
	float b = dot(q, cd) + r0 * dr, c = dot(q, q) - r0 * r0, t;
	if ((kind & oneRoot) != 0) {
		if (b == 0) return uint4(0);
		t = c / (2 * b);
		if (r0 + t * dr < 0) return uint4(0);
	} else {
		float d = b * b - a * c;
		if (d < 0) return uint4(0);
		d = sqrt(d);
		// b and d can be nearly the same, so they are only added.
		float s = b < 0 ? b - d : b + d, t1 = s / a, t2 = s == 0 ? t1 : c / s;
		t = max(t1, t2);
		if (r0 + t * dr < 0) t = min(t1, t2);
		if (r0 + t * dr < 0) return uint4(0);
	}
	int i = spread(t, kind);
	return i < 0 ? uint4(0) : colour(words, table, kind, uint(i), at);
}

// angle is atan(v.y, v.x). Vulkan lets the built-in one be far off; this one
// is the same on every card.
inline float angle(float2 v) {
	float2 a = abs(v);
	float big = max(a.x, a.y), t = big == 0 ? 0.0f : min(a.x, a.y) / big, base = 0;
	if (t > 0.41421356f) {
		t = (t - 1) / (t + 1);
		base = 0.78539816f;
	}
	float z = t * t;
	float r = base + (((8.05374449538e-2f * z - 1.38776856032e-1f) * z + 1.99777106478e-1f) * z - 3.33329491539e-1f) * z * t + t;
	if (a.y > a.x) r = 1.57079633f - r;
	if (v.x < 0) r = 3.14159265f - r;
	return v.y < 0 ? -r : r;
}

inline uint4 conic(const device uint *words, Pixel px, uint p) {
	int2 at = onCanvas(words, px, p);
	uint kind = words[p + 1], table = words[p + 2];
	float2 q = offset(words, p + 3, at);
	float t = angle(q) * 0.15915494309f - number(words, p + 9);
	// No number becomes 0 here.
	return colour(words, table, kind, uint((t - floor(t)) * 1023 + 0.5f), at);
}

// Bits of an image's kind.
constant uint tileX = 1, tileY = 2, nearest = 4, clampEdges = 8;

// Neither side of % is negative: the result of that would be undefined.
inline int wrap(int i, int n) { return i < 0 ? n - 1 - (-1 - i) % n : i % n; }

inline uint4 texel(texture2d<float, access::read> image, int2 p, int2 origin, int2 size, uint kind) {
	if ((kind & clampEdges) != 0) {
		p = clamp(p, int2(0), size - 1);
	} else {
		if ((kind & tileX) != 0) p.x = wrap(p.x, size.x);
		if ((kind & tileY) != 0) p.y = wrap(p.y, size.y);
		if (any(p < int2(0)) || any(p >= size)) return uint4(0);
	}
	return fetch(image, origin + p);
}

inline uint4 sampled(const device uint *words, texture2d<float, access::read> image, Pixel px, uint p) {
	int2 at = onCanvas(words, px, p);
	uint kind = words[p + 1];
	int2 size = halves(words[p + 2]), origin = halves(words[p + 3]);
	uint2 u = position(words, p + 4, at), v = position(words, p + 10, at);
	int2 i = int2(int(u.x), int(v.x));
	if ((kind & nearest) != 0) return texel(image, i, origin, size, kind);
	uint2 w1 = ((uint2(u.y, v.y) >> 23) + 1) >> 1, w0 = 256 - w1;
	uint4 top = texel(image, i, origin, size, kind) * w0.x + texel(image, i + int2(1, 0), origin, size, kind) * w1.x;
	uint4 bottom = texel(image, i + int2(0, 1), origin, size, kind) * w0.x + texel(image, i + 1, origin, size, kind) * w1.x;
	return (top * w0.y + bottom * w1.y + 32768) >> 16;
}

// grid is an image that isn't turned. The CPU has looked up each column's
// and row's two texels and the second one's weight of 256.
inline uint4 grid(const device uint *words, texture2d<float, access::read> image, Pixel px, uint p) {
	int2 at = px.position - halves(words[p]), origin = halves(words[p + 2]);
	uint column = p + 3 + 2 * uint(at.x), row = p + 3 + 2 * (words[p + 1] + uint(at.y));
	int2 x = halves(words[column]), y = halves(words[row]);
	uint wx = words[column + 1], wy = words[row + 1];
	uint4 t[4];
	for (int i = 0; i < 4; i++) {
		int2 q = int2((i & 1) == 0 ? x.x : x.y, i < 2 ? y.x : y.y);
		t[i] = q.x == 0xffff || q.y == 0xffff ? uint4(0) : fetch(image, origin + q);
	}
	return ((t[0] * (256 - wx) + t[1] * wx) * (256 - wy) + (t[2] * (256 - wx) + t[3] * wx) * wy + 32768) >> 16;
}

inline uint4 unpack(uint c) { return uint4(c >> 16, c >> 8, c, c >> 24) & 255u; }

// A shadow's shape is blurred in blocks of f x f pixels; image holds those
// from "from" to "to". block returns one.
inline uint block(texture2d<float, access::read> image, int2 i, int2 from, int2 to) {
	if (any(i < from) || any(i >= to)) return 0;
	return fetch(image, i - from).a;
}

// blurred returns the coverage of the shadow at the pixel: the blocks
// around it, scaled back up as blurPix does.
inline uint blurred(const device uint *words, texture2d<float, access::read> image, Pixel px, uint p) {
	int f = int(words[p + 1]);
	int2 at = onCanvas(words, px, p) - int2(int(words[p + 2]), int(words[p + 3])); // from where the blocks begin
	int2 from = int2(int(words[p + 4]), int(words[p + 5])), to = int2(int(words[p + 6]), int(words[p + 7]));
	if (f == 1) return block(image, at, from, to);
	// f is even: the pixel is between the middles of block i and the next.
	// The shift is by GLSL's findMSB(f), and rounds down also below zero.
	int2 s = at - f / 2, i = s >> int(31 - clz(uint(f)));
	uint2 w = uint2(2 * (s - i * f) + 1) * uint(128 / f);
	uint top = block(image, i, from, to) * (256 - w.x) + block(image, i + int2(1, 0), from, to) * w.x;
	uint bottom = block(image, i + int2(0, 1), from, to) * (256 - w.x) + block(image, i + 1, from, to) * w.x;
	return (top * (256 - w.y) + bottom * w.y + 32768) >> 16;
}

fragment float4 paint(Corner in [[stage_in]], const device uint *words [[buffer(0)]],
	texture2d<float, access::read> atlas0 [[texture(0)]], texture2d<float, access::read> atlas1 [[texture(1)]],
	texture2d<float, access::read> atlas2 [[texture(2)]], texture2d<float, access::read> atlas3 [[texture(3)]],
	texture2d<float, access::read> image [[texture(4)]]) {
	Pixel px = pixelOf(in);
	Atlas atlas = {atlas0, atlas1, atlas2, atlas3};
	uint4 c;
	uint k = coverage(words, atlas, px), a = opacity(px.flags);
	switch ((px.flags >> 2) & 7u) {
	case 0: c = unpack(px.data.z); break;
	case 1: c = fetch(image, halves(px.data.z) + px.at); break;
	case 2: c = linear(words, px, px.data.z); break;
	case 3: c = radial(words, px, px.data.z); break;
	case 4: c = conic(words, px, px.data.z); break;
	case 5: c = sampled(words, image, px, px.data.z); break;
	case 6: c = grid(words, image, px, px.data.z); break;
	default: // a colour, covered as far as the shadow is
		c = unpack(words[px.data.z + 8]);
		k = scale(uint4(k), blurred(words, image, px, px.data.z)).x;
	}
	// Under source-over the opacity is part of the coverage. In other
	// modes a shape is a layer, faded afterwards.
	c = (px.flags & 32u) != 0 ? scale(scale(c, k), a) : scale(c, scale(uint4(k), a).x);
	return float4(c) / 255;
}
