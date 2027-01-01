// What was drawn before flies towards the viewer, turns and fades. Each frame
// adds the wave of the sound to it.
uniform sampler2D wave;
uniform sampler2D spectrum;
uniform float bass;

vec3 hue(float h) {
	return 0.5 + 0.5 * cos(6.2832 * (h + vec3(0.0, 0.33, 0.67)));
}

void mainImage(out vec4 color, in vec2 pos) {
	vec2 p = (pos - 0.5 * iResolution.xy) / iResolution.y;
	float r = length(p);

	// Where this pixel was a frame ago.
	float turn = 0.012 * sin(iTime * 0.23) + 0.01 * (0.5 - r);
	float zoom = 0.985 - 0.02 * bass;
	vec2 q = mat2(cos(turn), sin(turn), -sin(turn), cos(turn)) * p * zoom;
	q += 0.0015 * vec2(sin(p.y * 9.0 + iTime), cos(p.x * 8.0 - iTime * 0.8));
	vec3 old = texture(canvas, q * iResolution.y / iResolution.xy + 0.5).rgb;
	old = max(old * vec3(0.968, 0.962, 0.972) - 0.0008, 0.0);

	// The wave around a circle that breathes with the bass.
	float a = atan(p.y, p.x) / 6.2832 + 0.5;
	float w = texture(wave, vec2(abs(2.0 * a - 1.0), 0.5)).r;
	float d = abs(r - 0.16 - 0.05 * bass - 0.12 * w);
	float line = smoothstep(0.008, 0.001, d);

	// Sparks outside of it, one for each tone.
	float tone = texture(spectrum, vec2(abs(2.0 * a - 1.0), 0.5)).r;
	float spark = tone * tone * smoothstep(0.02, 0.0, abs(r - 0.3 - 0.12 * tone));

	vec3 c = hue(a + iTime * 0.05) * line + hue(iTime * 0.07 + 0.5) * spark * 0.35;
	color = vec4(old + c, 1.0);
}
