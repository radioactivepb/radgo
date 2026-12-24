#include "common.hlsl"

// umulExtended and uaddCarry do what GLSL's do, which HLSL doesn't have.
void umulExtended(uint x, uint y, out uint hi, out uint lo) {
	uint x0 = x & 0xffffu, x1 = x >> 16, y0 = y & 0xffffu, y1 = y >> 16;
	uint low = x0 * y0, mid0 = x0 * y1, mid1 = x1 * y0, high = x1 * y1;
	uint middle = (low >> 16) + (mid0 & 0xffffu) + (mid1 & 0xffffu);
	hi = high + (mid0 >> 16) + (mid1 >> 16) + (middle >> 16);
	lo = x * y;
}

uint uaddCarry(uint x, uint y, out uint carry) {
	uint sum = x + y;
	carry = sum < x ? 1u : 0u;
	return sum;
}

// Positions in images and along linear gradients are 64-bit numbers with 32
// bits after the point, high word first. The CPU has them as float64; in
// float32 a hard edge between two colours could land on the next pixel.
uint2 times(uint2 a, int n) {
	uint hi, lo;
	umulExtended(a.y, uint(n), hi, lo);
	if (n < 0) hi -= a.y;
	return uint2(hi + a.x * uint(n), lo);
}

uint2 add(uint2 a, uint2 b) {
	uint carry;
	uint lo = uaddCarry(a.y, b.y, carry);
	return uint2(a.x + b.x + carry, lo);
}

uint2 pair(uint i) { return uint2(words[i], words[i + 1]); }

// device returns the pixel's place on the canvas, for a paint at p. A layer
// is a part of it. Paints count from the canvas's corner, so that a pixel
// comes out the same in any layer.
int2 device(uint p) {
	uint v = words[p];
	return int2(fragCoord) + int2(int(v << 16) >> 16, int(v) >> 16);
}

// position returns a*x + b*y + c for the middle of the pixel, where words[i]
// has a/2, b/2 and c.
uint2 position(uint i, int2 at) {
	int2 n = 2 * at + 1;
	return add(add(times(pair(i), n.x), times(pair(i + 2), n.y)), pair(i + 4));
}

static const uint bayer[16] = { 8, 136, 40, 168, 200, 72, 232, 104, 56, 184, 24, 152, 248, 120, 216, 88 };

// Bits of a gradient's kind.
static const uint spreadMask = 3, repeat = 1, reflect_ = 2, dithered = 4, oneRoot = 8;

// colour returns the colour at entry i of a gradient's table.
uint4 colour(uint table, uint kind, uint i, int2 at) {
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
int spread(float t, uint kind) {
	switch (kind & spreadMask) {
	case repeat:
		if (!(abs(t) < 1e30)) return -1;
		t -= floor(t);
		break;
	case reflect_:
		if (!(abs(t) < 1e30)) return -1;
		t = abs(t);
		t -= 2 * floor(t / 2);
		if (t > 1) t = 2 - t;
		break;
	}
	return int(clamp(t, 0, 1) * 1023 + 0.5);
}

// linear is a word of HLSL's, hence the underscore.
uint4 linear_(uint p) {
	int2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	uint2 t = position(p + 3, at);
	uint2 i = uint2(0, 0);
	switch (kind & spreadMask) {
	case repeat:
		i = add(times(uint2(0, t.y), 1023), uint2(0, 0x80000000u));
		break;
	case reflect_:
		if (int(t.x) < 0) t = add(~t, uint2(0, 1)); // -t
		i = times(uint2(0, t.y), 1023);
		if ((t.x & 1u) != 0) i = add(uint2(1023, 0), add(~i, uint2(0, 1)));
		i = add(i, uint2(0, 0x80000000u));
		break;
	default: // the table's entry, not t
		i.x = uint(clamp(int(t.x), 0, 1023));
		break;
	}
	return colour(table, kind, i.x, at);
}

float number(uint i) { return asfloat(words[i]); }

// offset returns the middle of the pixel under the transform at words[i].
float2 offset(uint i, int2 at) {
	float2 p = float2(at) + 0.5;
	return float2(number(i), number(i + 1)) * p.x + float2(number(i + 2), number(i + 3)) * p.y + float2(number(i + 4), number(i + 5));
}

// The two-circle gradient; see radialPainter in gfx.
uint4 radial(uint p) {
	int2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	float2 q = offset(p + 3, at);
	float2 cd = float2(number(p + 9), number(p + 10));
	float r0 = number(p + 11), dr = number(p + 12), a = number(p + 13);
	float b = dot(q, cd) + r0 * dr, c = dot(q, q) - r0 * r0, t;
	if ((kind & oneRoot) != 0) {
		if (b == 0) return uint4(0, 0, 0, 0);
		t = c / (2 * b);
		if (r0 + t * dr < 0) return uint4(0, 0, 0, 0);
	} else {
		float d = b * b - a * c;
		if (d < 0) return uint4(0, 0, 0, 0);
		d = sqrt(d);
		// b and d can be nearly the same, so they are only added.
		float s = b < 0 ? b - d : b + d, t1 = s / a, t2 = s == 0 ? t1 : c / s;
		t = max(t1, t2);
		if (r0 + t * dr < 0) t = min(t1, t2);
		if (r0 + t * dr < 0) return uint4(0, 0, 0, 0);
	}
	int i = spread(t, kind);
	if (i < 0) return uint4(0, 0, 0, 0);
	return colour(table, kind, uint(i), at);
}

// angle is atan(v.y, v.x). Direct3D, like Vulkan, lets the built-in one be
// far off.
float angle(float2 v) {
	float2 a = abs(v);
	float big = max(a.x, a.y), t = big == 0 ? 0 : min(a.x, a.y) / big, base = 0;
	if (t > 0.41421356) {
		t = (t - 1) / (t + 1);
		base = 0.78539816;
	}
	float z = t * t;
	float r = base + (((8.05374449538e-2 * z - 1.38776856032e-1) * z + 1.99777106478e-1) * z - 3.33329491539e-1) * z * t + t;
	if (a.y > a.x) r = 1.57079633 - r;
	if (v.x < 0) r = 3.14159265 - r;
	return v.y < 0 ? -r : r;
}

uint4 conic(uint p) {
	int2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	float2 q = offset(p + 3, at);
	float t = angle(q) * 0.15915494309 - number(p + 9);
	return colour(table, kind, uint((t - floor(t)) * 1023 + 0.5), at);
}

// Bits of an image's kind.
static const uint tileX = 1, tileY = 2, nearest = 4, clampEdges = 8;

// The remainders are of numbers that are 0 or more, so they are taken
// without signs.
int wrap(int i, int n) {
	if (i < 0) return n - 1 - int(uint(-1 - i) % uint(n));
	return int(uint(i) % uint(n));
}

uint4 texel(int2 p, int2 origin, int2 size, uint kind) {
	if ((kind & clampEdges) != 0) {
		p = clamp(p, int2(0, 0), size - 1);
	} else {
		if ((kind & tileX) != 0) p.x = wrap(p.x, size.x);
		if ((kind & tileY) != 0) p.y = wrap(p.y, size.y);
		if (any(p < 0) || any(p >= size)) return uint4(0, 0, 0, 0);
	}
	return fetch(image, origin + p);
}

uint4 sampled(uint p) {
	int2 at = device(p);
	uint kind = words[p + 1];
	int2 size = halves(words[p + 2]), origin = halves(words[p + 3]);
	uint2 u = position(p + 4, at), v = position(p + 10, at);
	int2 i = int2(u.x, v.x);
	if ((kind & nearest) != 0) return texel(i, origin, size, kind);
	uint2 w1 = ((uint2(u.y, v.y) >> 23) + 1u) >> 1, w0 = 256u - w1;
	uint4 top = texel(i, origin, size, kind) * w0.x + texel(i + int2(1, 0), origin, size, kind) * w1.x;
	uint4 bottom = texel(i + int2(0, 1), origin, size, kind) * w0.x + texel(i + 1, origin, size, kind) * w1.x;
	return (top * w0.y + bottom * w1.y + 32768u) >> 16;
}

// grid is an image that isn't turned. The CPU has looked up each column's
// and row's two texels and the second one's weight of 256.
uint4 grid(uint p) {
	int2 at = int2(fragCoord) - halves(words[p]), origin = halves(words[p + 2]);
	uint column = p + 3 + uint(2 * at.x), row = p + 3 + 2 * (words[p + 1] + uint(at.y));
	int2 x = halves(words[column]), y = halves(words[row]);
	uint wx = words[column + 1], wy = words[row + 1];
	uint4 t[4];
	[unroll] for (int i = 0; i < 4; i++) {
		int2 q = int2((i & 1) == 0 ? x.x : x.y, i < 2 ? y.x : y.y);
		t[i] = q.x == int(0xffff) || q.y == int(0xffff) ? uint4(0, 0, 0, 0) : fetch(image, origin + q);
	}
	return ((t[0] * (256u - wx) + t[1] * wx) * (256u - wy) + (t[2] * (256u - wx) + t[3] * wx) * wy + 32768u) >> 16;
}

uint4 unpack(uint c) { return uint4(c >> 16, c >> 8, c, c >> 24) & 255u; }

// A shadow's shape is blurred in blocks of f x f pixels; image holds those
// from "from" to "to". block returns one.
uint block(int2 i, int2 from, int2 to) {
	if (any(i < from) || any(i >= to)) return 0;
	return fetch(image, i - from).a;
}

// blurred returns the coverage of the shadow at the pixel: the blocks
// around it, scaled back up as blurPix does.
uint blurred(uint p) {
	int f = int(words[p + 1]);
	int2 at = device(p) - int2(words[p + 2], words[p + 3]); // from where the blocks begin
	int2 from = int2(words[p + 4], words[p + 5]), to = int2(words[p + 6], words[p + 7]);
	if (f == 1) return block(at, from, to);
	// f is even: the pixel is between the middles of block i and the next.
	int2 s = at - (f >> 1), i = s >> firstbithigh(uint(f));
	uint2 w = uint2(2 * (s - i * f) + 1) * (128u / uint(f));
	uint top = block(i, from, to) * (256u - w.x) + block(i + int2(1, 0), from, to) * w.x;
	uint bottom = block(i + int2(0, 1), from, to) * (256u - w.x) + block(i + 1, from, to) * w.x;
	return (top * (256u - w.y) + bottom * w.y + 32768u) >> 16;
}

float4 main(Varyings v) : SV_Target0 {
	inputs(v);
	uint4 c;
	uint k = coverage(), a = opacity();
	switch ((flags >> 2) & 7u) {
	case 0: c = unpack(data.z); break;
	case 1: c = fetch(image, halves(data.z) + at); break;
	case 2: c = linear_(data.z); break;
	case 3: c = radial(data.z); break;
	case 4: c = conic(data.z); break;
	case 5: c = sampled(data.z); break;
	case 6: c = grid(data.z); break;
	default: // a colour, covered as far as the shadow is
		c = unpack(words[data.z + 8]);
		k = scale((uint4)k, blurred(data.z)).x;
		break;
	}
	// Under source-over the opacity is part of the coverage. In other
	// modes a shape is a layer, faded afterwards.
	if ((flags & 32u) != 0)
		c = scale(scale(c, k), a);
	else
		c = scale(c, scale((uint4)k, a).x);
	return float4(c) / 255;
}
