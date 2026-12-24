#version 450
// One instance is a rectangle in the target's pixels. Its corners come from
// the vertex number, so there is no vertex buffer. See device.Instance.
struct Instance { uint min, max, coverage, flags, paint, more; };
layout(std430, set = 0, binding = 0) readonly buffer Instances { Instance instances[]; };
layout(push_constant) uniform Push { vec2 target; } push;
layout(location = 0) flat out ivec2 corner;
layout(location = 1) flat out int width;
layout(location = 2) flat out uvec4 data; // coverage, flags, paint, more

ivec2 signed16(uint v) { return ivec2(int(v << 16) >> 16, int(v) >> 16); }

void main() {
	Instance q = instances[gl_InstanceIndex];
	ivec2 a = signed16(q.min), b = signed16(q.max);
	ivec2 p = ivec2((gl_VertexIndex & 1) == 0 ? a.x : b.x, gl_VertexIndex < 2 ? a.y : b.y);
	gl_Position = vec4(vec2(p) / push.target * 2 - 1, 0, 1);
	corner = a;
	width = b.x - a.x;
	data = uvec4(q.coverage, q.flags, q.paint, q.more);
}
