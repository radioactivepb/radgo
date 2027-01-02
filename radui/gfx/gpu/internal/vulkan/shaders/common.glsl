// What the fragment shaders share. Colours are premultiplied, red first,
// in whole numbers from 0 to 255: every step rounds as gfx.Surface does.
#extension GL_EXT_samplerless_texture_functions : require

layout(std430, set = 0, binding = 1) readonly buffer Words { uint words[]; };
// The pages of coverage are textures of their own: an array would need an
// index that may differ between instances, which not every card can do.
layout(set = 0, binding = 2) uniform texture2D atlas0;
layout(set = 0, binding = 3) uniform texture2D atlas1;
layout(set = 0, binding = 4) uniform texture2D atlas2;
layout(set = 0, binding = 5) uniform texture2D atlas3;
layout(set = 0, binding = 6) uniform texture2D image;
layout(set = 0, binding = 7) uniform texture2D below; // what is on the target
layout(location = 0) flat in ivec2 corner;
layout(location = 1) flat in int width;
layout(location = 2) flat in uvec4 data; // coverage, flags, paint, more
layout(location = 0) out vec4 frag;

uint flags = data.y;
ivec2 at = ivec2(gl_FragCoord.xy) - corner; // in the rectangle

ivec2 halves(uint v) { return ivec2(v & 0xffffu, v >> 16); }
// Only a texture of floats has more than 1 or less than 0: an HDR window's.
uvec4 fetch(texture2D t, ivec2 p) { return uvec4(clamp(texelFetch(t, p, 0), 0, 1) * 255 + 0.5); }

// scale returns v*k/255, rounded.
uvec4 scale(uvec4 v, uint k) {
	uvec4 t = v * k + 128;
	return t + (t >> 8) >> 8;
}

// page returns the coverage at p in the atlas's page that the flags number.
uint page(ivec2 p) {
	float v;
	switch (flags >> 6 & 3u) {
	case 0: v = texelFetch(atlas0, p, 0).r; break;
	case 1: v = texelFetch(atlas1, p, 0).r; break;
	case 2: v = texelFetch(atlas2, p, 0).r; break;
	default: v = texelFetch(atlas3, p, 0).r;
	}
	return uint(v * 255 + 0.5);
}

uint coverage() {
	switch (flags & 3u) {
	case 1:
		return page(halves(data.x) + at);
	case 2:
		uint i = data.x + uint(at.y * width + at.x);
		return words[i >> 2] >> (i & 3u) * 8 & 255u;
	}
	return 255;
}

uint opacity() { return 255 - (flags >> 8 & 255u); }
