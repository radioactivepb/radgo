#version 450
#extension GL_GOOGLE_include_directive : require
#include "common.glsl"

// Text with a coverage for each colour channel, in a solid colour. The card
// adds frag to the target's pixel times one less covered: lcdPainter of gfx
// where that pixel is opaque.
layout(location = 0, index = 1) out vec4 covered;

// coverages returns the three of the pixel, red first.
uvec3 coverages() {
	uvec3 v;
	if ((flags & 3u) == 1u) {
		ivec2 p = halves(data.x) + ivec2(3 * at.x, at.y);
		for (int i = 0; i < 3; i++) v[i] = uint(texelFetch(atlas, p + ivec2(i, 0), 0).r * 255 + 0.5);
	} else {
		uint first = data.x + 3u * uint(at.y * width + at.x);
		for (uint i = 0u; i < 3u; i++) v[i] = words[(first + i) >> 2] >> ((first + i) & 3u) * 8 & 255u;
	}
	return v;
}

// scale3 returns v*k/255, rounded, channel by channel.
uvec3 scale3(uvec3 v, uvec3 k) {
	uvec3 t = v * k + 128u;
	return t + (t >> 8) >> 8;
}

void main() {
	uvec3 v = coverages();
	if (v == uvec3(0)) discard;
	uvec4 c = uvec4(data.z >> 16, data.z >> 8, data.z, data.z >> 24) & 255u;
	uint k = opacity();
	uvec3 each = scale3(v, uvec3(k));
	// The alpha is covered by the mean, which leaves an opaque one so.
	uint a = scale(uvec4(c.a), scale(uvec4((v.r + v.g + v.b + 1u) / 3u), k).x).x;
	frag = vec4(uvec4(scale3(c.rgb, each), a)) / 255;
	covered = vec4(uvec4(scale3(uvec3(c.a), each), a)) / 255;
}
