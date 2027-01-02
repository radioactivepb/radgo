// composite.frag of package vulkan; common.metal goes before this file.

// This puts a layer on a copy of what is below it, in any blend mode and
// through a clip. The modes are numbered as gfx.BlendMode; source-over is
// blended by the card instead. It is blendPixel of gfx, line by line.

inline float lum(float3 c) { return dot(c, float3(0.3f, 0.59f, 0.11f)); }
inline float sat(float3 c) { return max(max(c.r, c.g), c.b) - min(min(c.r, c.g), c.b); }

inline float3 setLum(float3 c, float l) {
	c += l - lum(c);
	l = lum(c);
	float n = min(min(c.r, c.g), c.b), x = max(max(c.r, c.g), c.b);
	// gfx does both steps one channel at a time with the same n and x.
	// The mean of a grey can round to the grey itself, a hair below 0 or
	// above 1. Neither step may divide then: 0/0 is no number, which would
	// blacken the pixel even where s.a is 0. The clamp at the end does it.
	if (n < 0 && l > n) c = l + (c - l) * l / (l - n);
	if (x > 1 && x > l) c = l + (c - l) * (1 - l) / (x - l);
	return c;
}

inline float3 setSat(float3 c, float s) {
	float n = min(min(c.r, c.g), c.b), x = max(max(c.r, c.g), c.b);
	return x > n ? (c - n) * s / (x - n) : float3(0);
}

inline float hardLight(float b, float s) { return s <= 0.5f ? b * 2 * s : b + (2 * s - 1) - b * (2 * s - 1); }

inline float separable(uint mode, float b, float s) {
	switch (mode) {
	case 11: return b * s;
	case 12: return b + s - b * s;
	case 13: return hardLight(s, b);
	case 14: return min(b, s);
	case 15: return max(b, s);
	case 16: return b == 0 ? 0.0f : s >= 1 ? 1.0f : min(1.0f, b / (1 - s));
	case 17: return b >= 1 ? 1.0f : s <= 0 ? 0.0f : 1 - min(1.0f, (1 - b) / s);
	case 18: return hardLight(b, s);
	case 19:
		if (s <= 0.5f) return b - (1 - 2 * s) * b * (1 - b);
		return b + (2 * s - 1) * ((b <= 0.25f ? ((16 * b - 12) * b + 4) * b : sqrt(b)) - b);
	case 20: return abs(b - s);
	case 21: return b + s - 2 * b * s;
	}
	return s;
}

inline uint4 blend(uint4 src, uint4 dst, uint mode) {
	// Dividing by 255 last keeps equal colours equal.
	float4 s = float4(src) / 255, d = float4(dst) / 255, o;
	switch (mode) {
	case 1: o = s; break;
	case 2: o = s * d.a; break;
	case 3: o = s * (1 - d.a); break;
	case 4: o = s * d.a + d * (1 - s.a); break;
	case 5: o = s * (1 - d.a) + d; break;
	case 6: o = d * s.a; break;
	case 7: o = d * (1 - s.a); break;
	case 8: o = s * (1 - d.a) + d * s.a; break;
	case 9: o = s * (1 - d.a) + d * (1 - s.a); break;
	case 10: o = min(s + d, float4(1)); break;
	default: {
		float3 cs = src.a > 0 ? float3(src.rgb) / float(src.a) : float3(0), cb = dst.a > 0 ? float3(dst.rgb) / float(dst.a) : float3(0), b;
		switch (mode) {
		case 22: b = setLum(setSat(cs, sat(cb)), lum(cb)); break;
		case 23: b = setLum(setSat(cb, sat(cs)), lum(cb)); break;
		case 24: b = setLum(cs, lum(cb)); break;
		case 25: b = setLum(cb, lum(cs)); break;
		default: b = float3(separable(mode, cb.r, cs.r), separable(mode, cb.g, cs.g), separable(mode, cb.b, cs.b));
		}
		o = float4(s.rgb * (1 - d.a) + d.rgb * (1 - s.a) + s.a * d.a * b, s.a + d.a - s.a * d.a);
	}
	}
	uint4 r = uint4(clamp(o, float4(0), float4(1)) * 255 + 0.5f);
	r.rgb = min(r.rgb, r.aaa);
	return r;
}

// kept says how much of what is below stays, for what is brighter than white:
// blend knows nothing of it.
inline float kept(uint mode, float a) {
	switch (mode) {
	case 1: case 2: case 3: return 0;
	case 5: case 10: return 1;
	case 6: case 8: return a;
	}
	return 1 - a;
}

fragment float4 composite(Corner in [[stage_in]], const device uint *words [[buffer(0)]],
	texture2d<float, access::read> atlas0 [[texture(0)]], texture2d<float, access::read> atlas1 [[texture(1)]],
	texture2d<float, access::read> atlas2 [[texture(2)]], texture2d<float, access::read> atlas3 [[texture(3)]],
	texture2d<float, access::read> image [[texture(4)]], texture2d<float, access::read> below [[texture(5)]]) {
	Pixel px = pixelOf(in);
	Atlas atlas = {atlas0, atlas1, atlas2, atlas3};
	uint k = coverage(words, atlas, px), mode = (px.flags >> 16) & 31u;
	if (k == 0) {
		discard_fragment(); // another rectangle may have it
		return float4(0);
	}
	float4 light = below.read(uint2(halves(px.data.w) + px.at));
	uint4 src = scale(fetch(image, halves(px.data.z) + px.at), opacity(px.flags)), dst = fetch(below, halves(px.data.w) + px.at);
	uint4 c = blend(src, dst, mode);
	if (k != 255) c = scale(c, k) + scale(dst, 255 - k);
	// The second part is 0 but on a texture of floats.
	return float4(c) / 255 + (light - clamp(light, 0.0f, 1.0f)) * mix(1.0f, kept(mode, float(src.a) / 255), float(k) / 255);
}
