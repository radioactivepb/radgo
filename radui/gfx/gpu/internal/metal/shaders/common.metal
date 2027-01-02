#include <metal_stdlib>
using namespace metal;

// What the shaders share; a library is this file followed by one of the
// others. These are ports of those of package vulkan, function by function:
// this file is paint.vert and common.glsl. Keep the two alike.

// One instance is a rectangle in the target's pixels. Its corners come from
// the vertex number, so there is no vertex buffer. See device.Instance.
struct Instance { uint min, max, coverage, flags, paint, more; };

struct Corner {
	float4 position [[position]]; // for a fragment: its pixel's middle
	int2 corner [[flat]];
	int width [[flat]];
	uint4 data [[flat]]; // coverage, flags, paint, more
};

inline int2 signed16(uint v) { return int2(int(v << 16) >> 16, int(v) >> 16); }

vertex Corner corners(uint vertexID [[vertex_id]], uint instanceID [[instance_id]],
	const device Instance *instances [[buffer(0)]], constant float2 &target [[buffer(1)]]) {
	const device Instance &q = instances[instanceID];
	int2 a = signed16(q.min), b = signed16(q.max);
	int2 p = int2((vertexID & 1) == 0 ? a.x : b.x, vertexID < 2 ? a.y : b.y);
	Corner v;
	// Pixels count down from the top, as in Vulkan, but Metal's y axis
	// points up.
	v.position = float4(float2(p) / target * float2(2, -2) + float2(-1, 1), 0, 1);
	v.corner = a;
	v.width = b.x - a.x;
	v.data = uint4(q.coverage, q.flags, q.paint, q.more);
	return v;
}

// Colours are premultiplied, red first, in whole numbers from 0 to 255:
// every step rounds as gfx.Surface does.

// The pages of coverage are textures of their own, as in GLSL. A struct
// that is passed on may hold textures if it holds nothing else.
struct Atlas { texture2d<float, access::read> atlas0, atlas1, atlas2, atlas3; };

// What GLSL has as globals: what a fragment knows of itself.
struct Pixel {
	int2 position; // on the target
	int width;
	uint4 data; // coverage, flags, paint, more
	uint flags;
	int2 at; // in the rectangle
};

inline Pixel pixelOf(Corner in) {
	int2 p = int2(in.position.xy);
	return {p, in.width, in.data, in.data.y, p - in.corner};
}

inline int2 halves(uint v) { return int2(int(v & 0xffffu), int(v >> 16)); }

// A read outside of a texture returns zeros. Only a texture of floats has more
// than 1 or less than 0: an HDR window's.
inline uint4 fetch(texture2d<float, access::read> t, int2 p) { return uint4(clamp(t.read(uint2(p)), 0.0f, 1.0f) * 255 + 0.5f); }

// scale returns v*k/255, rounded.
inline uint4 scale(uint4 v, uint k) {
	uint4 t = v * k + 128;
	return (t + (t >> 8)) >> 8;
}

// page returns the coverage at p in the atlas's page that the flags number.
inline uint page(Atlas atlas, uint flags, int2 p) {
	float v;
	switch ((flags >> 6) & 3u) {
	case 0: v = atlas.atlas0.read(uint2(p)).r; break;
	case 1: v = atlas.atlas1.read(uint2(p)).r; break;
	case 2: v = atlas.atlas2.read(uint2(p)).r; break;
	default: v = atlas.atlas3.read(uint2(p)).r;
	}
	return uint(v * 255 + 0.5f);
}

inline uint coverage(const device uint *words, Atlas atlas, Pixel px) {
	switch (px.flags & 3u) {
	case 1:
		return page(atlas, px.flags, halves(px.data.x) + px.at);
	case 2: {
		// In uint, which wraps as GLSL's int does.
		uint i = px.data.x + (uint(px.at.y) * uint(px.width) + uint(px.at.x));
		return (words[i >> 2] >> ((i & 3u) * 8)) & 255u;
	}
	}
	return 255;
}

inline uint opacity(uint flags) { return 255 - ((flags >> 8) & 255u); }
