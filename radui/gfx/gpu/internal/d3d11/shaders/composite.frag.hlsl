#include "common.hlsl"

// This puts a layer on a copy of what is below it, in any blend mode and
// through a clip. The modes are numbered as gfx.BlendMode; source-over is
// blended by the card instead. It is
// blendPixel of gfx, line by line.

float lum(float3 c) { return dot(c, float3(0.3, 0.59, 0.11)); }
float sat(float3 c) { return max(max(c.r, c.g), c.b) - min(min(c.r, c.g), c.b); }

float3 setLum(float3 c, float l) {
	c += l - lum(c);
	l = lum(c);
	float n = min(min(c.r, c.g), c.b), x = max(max(c.r, c.g), c.b);
	// gfx does both steps one channel at a time with the same n and x. For a
	// grey l can round to n or x, which would divide 0 by 0.
	if (n < 0 && l > n) c = l + (c - l) * l / (l - n);
	if (x > 1 && x > l) c = l + (c - l) * (1 - l) / (x - l);
	return c;
}

float3 setSat(float3 c, float s) {
	float n = min(min(c.r, c.g), c.b), x = max(max(c.r, c.g), c.b);
	return x > n ? (c - n) * s / (x - n) : float3(0, 0, 0);
}

float hardLight(float b, float s) { return s <= 0.5 ? b * 2 * s : b + (2 * s - 1) - b * (2 * s - 1); }

float separable(uint mode, float b, float s) {
	switch (mode) {
	case 11: return b * s;
	case 12: return b + s - b * s;
	case 13: return hardLight(s, b);
	case 14: return min(b, s);
	case 15: return max(b, s);
	case 16: return b == 0 ? 0 : s >= 1 ? 1 : min(1, b / (1 - s));
	case 17: return b >= 1 ? 1 : s <= 0 ? 0 : 1 - min(1, (1 - b) / s);
	case 18: return hardLight(b, s);
	case 19:
		if (s <= 0.5) return b - (1 - 2 * s) * b * (1 - b);
		return b + (2 * s - 1) * ((b <= 0.25 ? ((16 * b - 12) * b + 4) * b : sqrt(b)) - b);
	case 20: return abs(b - s);
	case 21: return b + s - 2 * b * s;
	}
	return s;
}

uint4 blend(uint4 src, uint4 dst, uint mode) {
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
	case 10: o = min(s + d, 1); break;
	default: {
		float3 cs = src.a > 0 ? float3(src.rgb) / float(src.a) : float3(0, 0, 0);
		float3 cb = dst.a > 0 ? float3(dst.rgb) / float(dst.a) : float3(0, 0, 0);
		float3 b;
		switch (mode) {
		case 22: b = setLum(setSat(cs, sat(cb)), lum(cb)); break;
		case 23: b = setLum(setSat(cb, sat(cs)), lum(cb)); break;
		case 24: b = setLum(cs, lum(cb)); break;
		case 25: b = setLum(cb, lum(cs)); break;
		default: b = float3(separable(mode, cb.r, cs.r), separable(mode, cb.g, cs.g), separable(mode, cb.b, cs.b)); break;
		}
		o = float4(s.rgb * (1 - d.a) + d.rgb * (1 - s.a) + s.a * d.a * b, s.a + d.a - s.a * d.a);
		break;
	}
	}
	uint4 r = uint4(clamp(o, 0, 1) * 255 + 0.5);
	r.rgb = min(r.rgb, r.aaa);
	return r;
}

// kept says how much of what is below stays, for what is brighter than white:
// blend knows nothing of it.
float kept(uint mode, float a) {
	switch (mode) {
	case 1: case 2: case 3: return 0;
	case 5: case 10: return 1;
	case 6: case 8: return a;
	}
	return 1 - a;
}

float4 main(Varyings v) : SV_Target0 {
	inputs(v);
	uint k = coverage(), mode = (flags >> 16) & 31u;
	if (k == 0) discard; // another rectangle may have it
	float4 light = below.Load(int3(halves(data.w) + at, 0));
	uint4 src = scale(fetch(image, halves(data.z) + at), opacity()), dst = fetch(below, halves(data.w) + at);
	uint4 c = blend(src, dst, mode);
	if (k != 255) c = scale(c, k) + scale(dst, 255u - k);
	// The second part is 0 but on a texture of floats.
	return float4(c) / 255 + (light - clamp(light, 0, 1)) * lerp(1, kept(mode, float(src.a) / 255), float(k) / 255);
}
