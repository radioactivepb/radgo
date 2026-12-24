#version 450
// One instance is a rectangle in device pixels. Its corners come from the
// vertex number, so there is no vertex buffer.
struct Instance { uint min; uint max; uint atlas; uint flags; uint color; uint unused; };
layout(std430, set = 0, binding = 0) readonly buffer Instances { Instance instances[]; };
layout(push_constant) uniform Push { vec2 target; } push;
layout(location = 0) flat out uint color;
layout(location = 1) flat out uint flags;
layout(location = 2) flat out ivec2 toAtlas;

ivec2 signed16(uint v) { return ivec2(int(v << 16) >> 16, int(v) >> 16); }

void main() {
	Instance q = instances[gl_InstanceIndex];
	ivec2 a = signed16(q.min), b = signed16(q.max);
	ivec2 p = ivec2((gl_VertexIndex & 1) == 0 ? a.x : b.x, gl_VertexIndex < 2 ? a.y : b.y);
	gl_Position = vec4(vec2(p) / push.target * 2 - 1, 0, 1);
	color = q.color;
	flags = q.flags;
	toAtlas = ivec2(q.atlas & 0xffffu, q.atlas >> 16) - a;
}
