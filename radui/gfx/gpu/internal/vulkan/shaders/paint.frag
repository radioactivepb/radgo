#version 450
#extension GL_GOOGLE_include_directive : require
#include "common.glsl"

// Positions in images and along linear gradients are 64-bit numbers with 32
// bits after the point, high word first. The CPU has them as float64; in
// float32 a hard edge between two colours could land on the next pixel.
uvec2 times(uvec2 a, int n) {
	uint hi, lo;
	umulExtended(a.y, uint(n), hi, lo);
	if (n < 0) hi -= a.y;
	return uvec2(hi + a.x * uint(n), lo);
}

uvec2 add(uvec2 a, uvec2 b) {
	uint carry, lo = uaddCarry(a.y, b.y, carry);
	return uvec2(a.x + b.x + carry, lo);
}

uvec2 pair(uint i) { return uvec2(words[i], words[i + 1]); }

// device returns the pixel's place on the canvas, for a paint at p. A layer
// is a part of it. Paints count from the canvas's corner, so that a pixel
// comes out the same in any layer.
ivec2 device(uint p) {
	uint v = words[p];
	return ivec2(gl_FragCoord.xy) + ivec2(int(v << 16) >> 16, int(v) >> 16);
}

// position returns a*x + b*y + c for the middle of the pixel, where words[i]
// has a/2, b/2 and c.
uvec2 position(uint i, ivec2 at) {
	ivec2 n = 2 * at + 1;
	return add(add(times(pair(i), n.x), times(pair(i + 2), n.y)), pair(i + 4));
}

const uint bayer[16] = { 8, 136, 40, 168, 200, 72, 232, 104, 56, 184, 24, 152, 248, 120, 216, 88 };

// Bits of a gradient's kind.
const uint spreadMask = 3, repeat = 1, reflect_ = 2, dithered = 4, oneRoot = 8;

// colour returns the colour at entry i of a gradient's table.
uvec4 colour(uint table, uint kind, uint i, ivec2 at) {
	i = min(i, 1023); // whatever a number that is none became
	if ((kind & dithered) == 0) {
		uint c = words[table + i];
		return uvec4(c >> 16, c >> 8, c, c >> 24) & 255u;
	}
	uint threshold = bayer[(at.y & 3) * 4 + (at.x & 3)];
	uint bg = words[table + 2 * i], ra = words[table + 2 * i + 1];
	uvec4 v = uvec4(ra & 0xffffu, bg >> 16, bg & 0xffffu, ra >> 16) + threshold >> 8;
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

uvec4 linear(uint p) {
	ivec2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	uvec2 t = position(p + 3, at);
	uvec2 i;
	switch (kind & spreadMask) {
	case repeat:
		i = add(times(uvec2(0, t.y), 1023), uvec2(0, 0x80000000u));
		break;
	case reflect_:
		if (int(t.x) < 0) t = add(~t, uvec2(0, 1)); // -t
		i = times(uvec2(0, t.y), 1023);
		if ((t.x & 1) != 0) i = add(uvec2(1023, 0), add(~i, uvec2(0, 1)));
		i = add(i, uvec2(0, 0x80000000u));
		break;
	default: // the table's entry, not t
		i.x = uint(clamp(int(t.x), 0, 1023));
	}
	return colour(table, kind, i.x, at);
}

float number(uint i) { return uintBitsToFloat(words[i]); }

// offset returns the middle of the pixel under the transform at words[i].
vec2 offset(uint i, ivec2 at) {
	vec2 p = vec2(at) + 0.5;
	return vec2(number(i), number(i + 1)) * p.x + vec2(number(i + 2), number(i + 3)) * p.y + vec2(number(i + 4), number(i + 5));
}

// The two-circle gradient; see radialPainter in gfx.
uvec4 radial(uint p) {
	ivec2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	vec2 q = offset(p + 3, at);
	vec2 cd = vec2(number(p + 9), number(p + 10));
	float r0 = number(p + 11), dr = number(p + 12), a = number(p + 13);
	float b = dot(q, cd) + r0 * dr, c = dot(q, q) - r0 * r0, t;
	if ((kind & oneRoot) != 0) {
		if (b == 0) return uvec4(0);
		t = c / (2 * b);
		if (r0 + t * dr < 0) return uvec4(0);
	} else {
		float d = b * b - a * c;
		if (d < 0) return uvec4(0);
		d = sqrt(d);
		// b and d can be nearly the same, so they are only added.
		float s = b < 0 ? b - d : b + d, t1 = s / a, t2 = s == 0 ? t1 : c / s;
		t = max(t1, t2);
		if (r0 + t * dr < 0) t = min(t1, t2);
		if (r0 + t * dr < 0) return uvec4(0);
	}
	int i = spread(t, kind);
	return i < 0 ? uvec4(0) : colour(table, kind, uint(i), at);
}

// angle is atan(v.y, v.x). Vulkan lets the built-in one be far off.
float angle(vec2 v) {
	vec2 a = abs(v);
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

uvec4 conic(uint p) {
	ivec2 at = device(p);
	uint kind = words[p + 1], table = words[p + 2];
	vec2 q = offset(p + 3, at);
	float t = angle(q) * 0.15915494309 - number(p + 9);
	return colour(table, kind, uint((t - floor(t)) * 1023 + 0.5), at);
}

// Bits of an image's kind.
const uint tileX = 1, tileY = 2, nearest = 4, clampEdges = 8;

int wrap(int i, int n) { return i < 0 ? n - 1 - (-1 - i) % n : i % n; }

uvec4 texel(ivec2 p, ivec2 origin, ivec2 size, uint kind) {
	if ((kind & clampEdges) != 0) {
		p = clamp(p, ivec2(0), size - 1);
	} else {
		if ((kind & tileX) != 0) p.x = wrap(p.x, size.x);
		if ((kind & tileY) != 0) p.y = wrap(p.y, size.y);
		if (any(lessThan(p, ivec2(0))) || any(greaterThanEqual(p, size))) return uvec4(0);
	}
	return fetch(image, origin + p);
}

uvec4 sampled(uint p) {
	ivec2 at = device(p);
	uint kind = words[p + 1];
	ivec2 size = halves(words[p + 2]), origin = halves(words[p + 3]);
	uvec2 u = position(p + 4, at), v = position(p + 10, at);
	ivec2 i = ivec2(u.x, v.x);
	if ((kind & nearest) != 0) return texel(i, origin, size, kind);
	uvec2 w1 = (uvec2(u.y, v.y) >> 23) + 1 >> 1, w0 = 256 - w1;
	uvec4 top = texel(i, origin, size, kind) * w0.x + texel(i + ivec2(1, 0), origin, size, kind) * w1.x;
	uvec4 bottom = texel(i + ivec2(0, 1), origin, size, kind) * w0.x + texel(i + 1, origin, size, kind) * w1.x;
	return top * w0.y + bottom * w1.y + 32768 >> 16;
}

// grid is an image that isn't turned. The CPU has looked up each column's
// and row's two texels and the second one's weight of 256.
uvec4 grid(uint p) {
	ivec2 at = ivec2(gl_FragCoord.xy) - halves(words[p]), origin = halves(words[p + 2]);
	uint column = p + 3 + 2 * at.x, row = p + 3 + 2 * (words[p + 1] + at.y);
	ivec2 x = halves(words[column]), y = halves(words[row]);
	uint wx = words[column + 1], wy = words[row + 1];
	uvec4 t[4];
	for (int i = 0; i < 4; i++) {
		ivec2 q = ivec2((i & 1) == 0 ? x.x : x.y, i < 2 ? y.x : y.y);
		t[i] = q.x == 0xffff || q.y == 0xffff ? uvec4(0) : fetch(image, origin + q);
	}
	return (t[0] * (256 - wx) + t[1] * wx) * (256 - wy) + (t[2] * (256 - wx) + t[3] * wx) * wy + 32768 >> 16;
}

uvec4 unpack(uint c) { return uvec4(c >> 16, c >> 8, c, c >> 24) & 255u; }

// A shadow's shape is blurred in blocks of f x f pixels; image holds those
// from "from" to "to". block returns one.
uint block(ivec2 i, ivec2 from, ivec2 to) {
	if (any(lessThan(i, from)) || any(greaterThanEqual(i, to))) return 0;
	return fetch(image, i - from).a;
}

// blurred returns the coverage of the shadow at the pixel: the blocks
// around it, scaled back up as blurPix does.
uint blurred(uint p) {
	int f = int(words[p + 1]);
	ivec2 at = device(p) - ivec2(words[p + 2], words[p + 3]); // from where the blocks begin
	ivec2 from = ivec2(words[p + 4], words[p + 5]), to = ivec2(words[p + 6], words[p + 7]);
	if (f == 1) return block(at, from, to);
	// f is even: the pixel is between the middles of block i and the next.
	ivec2 s = at - f / 2, i = s >> findMSB(f);
	uvec2 w = uvec2(2 * (s - i * f) + 1) * uint(128 / f);
	uint top = block(i, from, to) * (256 - w.x) + block(i + ivec2(1, 0), from, to) * w.x;
	uint bottom = block(i + ivec2(0, 1), from, to) * (256 - w.x) + block(i + 1, from, to) * w.x;
	return top * (256 - w.y) + bottom * w.y + 32768 >> 16;
}

void main() {
	uvec4 c;
	uint k = coverage(), a = opacity();
	switch (flags >> 2 & 7u) {
	case 0: c = unpack(data.z); break;
	case 1: c = fetch(image, halves(data.z) + at); break;
	case 2: c = linear(data.z); break;
	case 3: c = radial(data.z); break;
	case 4: c = conic(data.z); break;
	case 5: c = sampled(data.z); break;
	case 6: c = grid(data.z); break;
	default: // a colour, covered as far as the shadow is
		c = unpack(words[data.z + 8]);
		k = scale(uvec4(k), blurred(data.z)).x;
	}
	// Under source-over the opacity is part of the coverage. In other
	// modes a shape is a layer, faded afterwards.
	c = (flags & 32u) != 0 ? scale(scale(c, k), a) : scale(c, scale(uvec4(k), a).x);
	frag = vec4(c) / 255;
}
