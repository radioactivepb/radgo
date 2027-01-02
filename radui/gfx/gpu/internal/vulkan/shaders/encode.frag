#version 450
#extension GL_GOOGLE_include_directive : require
#include "common.glsl"

// The numbers that a screen needs for the light of the image's pixels. What
// the arguments are is in package device, type Encoding.
layout(push_constant) uniform Push { vec2 target; uint outputs, curve; float white; } push;

vec3 light(vec3 c) {
	vec3 v = abs(c);
	if (push.curve == 0) v = mix(pow((v + 0.055) / 1.055, vec3(2.4)), v / 12.92, lessThanEqual(v, vec3(0.04045)));
	else v = pow(v, vec3(2.2));
	return sign(c) * v;
}

// near rounds to what a float of 16 bits can be. Some cards cut the rest off
// instead, which would make colours darker.
vec4 near(vec4 v) { return uintBitsToFloat(floatBitsToUint(v) + 0x1000u & ~0x1fffu); }

void main() {
	vec4 c = texelFetch(image, halves(data.z) + at, 0);
	frag = c;
	if (push.outputs == 0) return;
	if (!(c.a > 0)) { frag = vec4(0); return; }
	vec3 v = light(c.rgb / c.a) * push.white;
	if (push.outputs == 1) {
		v = vec3(dot(vec3(0.6274039, 0.3292830, 0.0433131), v), dot(vec3(0.0690973, 0.9195404, 0.0113623), v),
			dot(vec3(0.0163914, 0.0880133, 0.8955953), v));
		v = pow(clamp(v, 0, 1), vec3(0.1593017578125));
		v = pow((0.8359375 + 18.8515625 * v) / (1 + 18.6875 * v), vec3(78.84375));
	}
	frag = near(vec4(v * c.a, c.a));
}
