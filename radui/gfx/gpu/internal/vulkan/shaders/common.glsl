// What the fragment shaders share. Colours are premultiplied, red first,
// in whole numbers from 0 to 255: every step rounds as gfx.Surface does.
#extension GL_EXT_samplerless_texture_functions : require

layout(std430, set = 0, binding = 1) readonly buffer Words { uint words[]; };
layout(set = 0, binding = 2) uniform texture2D atlas; // coverage
layout(set = 0, binding = 3) uniform texture2D image;
layout(set = 0, binding = 4) uniform texture2D below; // what is on the target
layout(location = 0) flat in ivec2 corner;
layout(location = 1) flat in int width;
layout(location = 2) flat in uvec4 data; // coverage, flags, paint, more
layout(location = 0) out vec4 frag;

uint flags = data.y;
ivec2 at = ivec2(gl_FragCoord.xy) - corner; // in the rectangle

ivec2 halves(uint v) { return ivec2(v & 0xffffu, v >> 16); }
uvec4 fetch(texture2D t, ivec2 p) { return uvec4(texelFetch(t, p, 0) * 255 + 0.5); }

// scale returns v*k/255, rounded.
uvec4 scale(uvec4 v, uint k) {
	uvec4 t = v * k + 128;
	return t + (t >> 8) >> 8;
}

uint coverage() {
	switch (flags & 3u) {
	case 1:
		return uint(texelFetch(atlas, halves(data.x) + at, 0).r * 255 + 0.5);
	case 2:
		uint i = data.x + uint(at.y * width + at.x);
		return words[i >> 2] >> (i & 3u) * 8 & 255u;
	}
	return 255;
}

uint opacity() { return 255 - (flags >> 8 & 255u); }
