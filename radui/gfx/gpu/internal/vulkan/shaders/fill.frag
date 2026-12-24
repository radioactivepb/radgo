#version 450
#extension GL_EXT_samplerless_texture_functions : require
layout(set = 0, binding = 2) uniform texture2D atlas;
layout(location = 0) flat in uint color; // premultiplied, B G R A bytes
layout(location = 1) flat in uint flags; // 1: coverage from the atlas
layout(location = 2) flat in ivec2 toAtlas;
layout(location = 0) out vec4 frag;

void main() {
	vec4 c = unpackUnorm4x8(color).bgra;
	if ((flags & 1u) != 0) {
		// Round to 8 bits here, as gfx.Surface does.
		c = floor(c * texelFetch(atlas, ivec2(gl_FragCoord.xy) + toAtlas, 0).r * 255 + 0.5) / 255;
	}
	frag = c;
}
